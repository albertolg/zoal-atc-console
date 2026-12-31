package transmission

import (
	"context"
	"log/slog"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Listeners is every flight the console knows, so a transmission can reach the
// other aircraft tuned to the same frequency.
type Listeners interface {
	List(ctx context.Context) ([]flight.Record, error)
}

// PilotListeners is a list that can be read without the aircraft the console
// flies, which is all that whether a person hears a channel turns on
// (flight.Flights). One that cannot is read whole.
type PilotListeners interface {
	Pilots(ctx context.Context) ([]flight.Record, error)
	Hearers(ctx context.Context, flightID string) ([]flight.Record, error)
}

// ChannelListeners is a list that can be read one channel at a time
// (flight.Flights). One that cannot is read whole.
type ChannelListeners interface {
	On(ctx context.Context, flightID string, channel contract.FrequencyHz) ([]flight.Record, error)
}

// on is the flights that settle who else hears what is said to or by flightID
// on channel.
func on(ctx context.Context, listeners Listeners, flightID string, channel contract.FrequencyHz) ([]flight.Record, error) {
	if narrow, ok := listeners.(ChannelListeners); ok {
		return narrow.On(ctx, flightID, channel)
	}
	return listeners.List(ctx)
}

// hearers is the flights that settle whether a real pilot hears what is said
// to or by flightID.
func hearers(ctx context.Context, listeners Listeners, flightID string) ([]flight.Record, error) {
	if narrow, ok := listeners.(PilotListeners); ok {
		return narrow.Hearers(ctx, flightID)
	}
	return listeners.List(ctx)
}

// pilotsOnly reads a list's real pilots as the whole of it, where it can.
type pilotsOnly struct{ Listeners }

func (p *pilotsOnly) List(ctx context.Context) ([]flight.Record, error) {
	if narrow, ok := p.Listeners.(PilotListeners); ok {
		return narrow.Pilots(ctx)
	}
	return p.Listeners.List(ctx)
}

// clear is whether a routine transmission may go out on its channel now: nobody
// is on the air, by the estimate every voice claims (frequency.Occupancy, which
// a real pilot's push-to-talk holds too), and everything said there before has
// finished playing in every cockpit still tuned to it (frequency.Hearings).
// Waiting here keeps a queue from piling up in a cockpit that is still saying
// the last thing. A record that cannot be read is clear.
//
// Only what is said in range of the addressee, or by the station itself,
// counts (frequency.Site).
//
// An instruction to a real pilot, or one that keeps any aircraft apart from
// traffic, is not held up by the channel kept for one
// (frequency.NextUpHolder); anything else is.
func (w *Worker) clear(ctx context.Context, addressee, station string, channel contract.FrequencyHz, duty Duty) bool {
	if channel == 0 {
		return true
	}
	now := w.config.Now()
	if !w.stillAudible(ctx, addressee, channel, now) {
		// Only the console's own aircraft hear it: it goes as soon as it is
		// decided.
		return true
	}
	site := w.siteOf(ctx, addressee, station)
	if w.occupancy != nil {
		var except []string
		if duty.ahead() {
			except = append(except, frequency.AnyNextUp)
		}
		if quiet, err := w.occupancy.QuietFrom(ctx, channel, site, now, except...); err == nil && quiet.After(now) {
			return false
		}
	}
	heard, err := frequency.Heard(ctx, w.hearings, channel, site, func(ctx context.Context, listener string) bool {
		record, found, err := w.flights.Get(ctx, listener)
		if err != nil {
			return true // not known to be gone; the hearing's lapse still holds
		}
		return found && record.Addressable(channel, w.config.Freshness, w.config.Now())
	})
	if err != nil {
		w.log.Debug("could not read who owes the frequency", "frequency_hz", int64(channel), "error", err)
	}
	return heard
}

// siteOf is where a station speaks to addressee from: where the aircraft is. One
// that cannot be read is a place not known, in range of everywhere.
func (w *Worker) siteOf(ctx context.Context, addressee, station string) frequency.Site {
	record, found, err := w.flights.Get(ctx, addressee)
	if err != nil || !found {
		return frequency.Site{Station: station}
	}
	recordSite := record.Site()
	return recordSite.For(station)
}

// audible is whether a real pilot can hear what is said to addressee on channel
// now (flight.Audible). A list that cannot be read, or a worker with no list,
// counts as somebody, so the channel keeps the pace a person needs.
func (w *Worker) audible(ctx context.Context, addressee string, channel contract.FrequencyHz, now time.Time) bool {
	listeners, ok := w.flights.(Listeners)
	if !ok {
		return true
	}
	records, err := hearers(ctx, listeners, addressee)
	if err != nil {
		return true
	}
	return flight.Audible(records, addressee, channel, w.config.Freshness, now)
}

// othersOn is every other aircraft that hears what is said to addressee on a
// channel now (flight.Listening). A list that cannot be read is logged and
// counts as nobody: the addressee still hears it.
func (w *Worker) othersOn(ctx context.Context, addressee string, channel contract.FrequencyHz, now time.Time) []flight.Record {
	listeners, ok := w.flights.(Listeners)
	if !ok {
		return nil
	}
	records, err := on(ctx, listeners, addressee, channel)
	if err != nil {
		w.log.Warn("transmission not shared on the frequency", "flight_id", addressee, "error", err)
		return nil
	}
	return flight.Listening(records, addressee, channel, w.config.Freshness, now)
}

// Owing is the listeners an AI aircraft waits on to hear something said on
// its channel: the real pilots whose cockpits say when they have.
func Owing(listeners []flight.Record) []string {
	var owed []string
	for _, record := range listeners {
		if !flight.Simulated(record.ID) && record.Can(wire.CapabilityHeardAck) {
			owed = append(owed, record.ID)
		}
	}
	return owed
}

// expect records who owes a hearing of something said on channel, and is the
// hearing's ID. It is empty when nobody owes one or it could not be recorded:
// an AI aircraft then acts on what it heard without waiting, and the channel is
// clear by its estimate alone.
func expect(ctx context.Context, hearings frequency.Hearings, id string, channel contract.FrequencyHz,
	site frequency.Site, owed []string, log *slog.Logger) string {
	if hearings == nil || len(owed) == 0 {
		return ""
	}
	if err := hearings.Expect(ctx, id, channel, site, owed, frequency.LongestHearing); err != nil {
		log.Warn("hearing not recorded; the ai aircraft will not wait for the frequency", "id", id, "error", err)
		return ""
	}
	return id
}

// partyLine speaks a transmission to every other aircraft tuned to its
// frequency and in range of it, as a radio does.
//
// On a real frequency every aircraft hears every transmission: the clearance
// for the aircraft ahead is how the one behind knows what is happening, and a
// pilot about to call waits for the frequency to go quiet. Each listener gets
// the same words in the same voice at the same moment. There is no generation,
// so its aircraft acknowledges nothing: the delivery that counts is the
// addressee's. Where hearing names a record, the listeners who owe it are asked
// to say when it has played.
func (w *Worker) partyLine(ctx context.Context, decided event.Envelope, transmission contract.Transmission,
	voice int, listeners []flight.Record, hearing string) {
	now := w.config.Now()
	for _, record := range listeners {
		frame := speech(transmission, 0, playable(voice, record))
		owes := hearing != "" && !flight.Simulated(record.ID) && record.Can(wire.CapabilityHeardAck)
		if owes {
			frame.HeardID = hearing
		}
		envelope, err := gateway.NewEgressEnvelope(transmission.ID+":heard:"+record.ID, now, record.ID,
			record.Epoch, frame)
		if err == nil {
			envelope.StationID = transmission.StationID
			envelope.Trace(decided)
			_, err = w.stream.Publish(ctx, gateway.EgressStream(record.ID), envelope)
		}
		if err != nil {
			w.log.Warn("transmission not heard by another aircraft on the frequency",
				"flight_id", record.ID, "transmission_id", transmission.ID, "error", err)
			if owes {
				// Never sent, so never to be heard: nobody waits on it.
				_ = w.hearings.Heard(context.WithoutCancel(ctx), hearing, record.ID)
			}
		}
	}
}
