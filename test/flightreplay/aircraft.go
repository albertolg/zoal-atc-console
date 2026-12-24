package flightreplay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// The replay plays the aircraft, and this is the half of that which listens.
//
// It matters more than it looks. A transmission is not finished when a
// controller commits it: it goes to the flight's egress stream, the console
// holding the socket writes it, and the aeroplane acknowledges. Deadlines about
// the pilot are armed from that acknowledgement — a readback window opens when
// the pilot could hear the words, not when the worker got round to them — and a
// role records an instruction as heard only once it arrived.
//
// So a replay with nobody acknowledging is not a replay with a cosmetic gap in
// its transcript. It is a console talking to a deaf aeroplane: every readback
// window stays shut, every instruction stays unheard, and the controllers go on
// deciding as though nothing they said ever landed. The first run of this
// harness did exactly that and every one of its twenty-two transmissions was
// marked undelivered.
//
// There is no gateway here on purpose. The captured telemetry carries the
// connection and fencing epoch of the flight as it was flown, and a real
// gateway accepting a new socket would claim the flight under a new epoch and
// fence that telemetry straight out. So the replay holds the lease itself and
// answers its own egress, which is the same bargain: it is the aircraft.
// listen acknowledges everything the facility transmits to this flight.
//
// Through the egress consumer group the gateway would use, because that stream
// has exactly one legitimate reader and the replay is standing in for it.
//
// The basis is named honestly. The shipped client acknowledges once it has
// handed the words to the simulator's speech API and the estimated playback
// window has elapsed; a replay has no speech and no window, and says "replayed"
// rather than claiming a playback that never happened.
func (c *Console) listen(ctx context.Context, flightID string, identity gateway.Identity) error {
	stream := gateway.EgressStream(flightID)
	if err := c.streams.EnsureGroup(ctx, stream, gateway.EgressGroup); err != nil {
		return err
	}
	go func() {
		for ctx.Err() == nil {
			if err := c.acknowledge(ctx, stream, flightID, identity); err != nil && ctx.Err() == nil {
				c.log.Debug("replay aircraft could not acknowledge", "error", err)
				select {
				case <-ctx.Done():
				case <-time.After(250 * time.Millisecond):
				}
			}
		}
	}()
	return nil
}

func (c *Console) acknowledge(ctx context.Context, stream, flightID string, identity gateway.Identity) error {
	frames, err := c.streams.ReadNew(ctx, stream, gateway.EgressGroup, "replay-aircraft",
		32, 200*time.Millisecond)
	if err != nil {
		return err
	}
	for _, delivery := range frames {
		generation, text, spoken := generationOf(delivery.Event)
		if spoken {
			// A pilot who is told to contact somebody goes there, and the
			// replay's radio has to know where "there" is.
			boarded := c.pilotOf(flightID)
			if boarded != nil {
				boarded.radio.told(text)
			}
			result := gateway.DeliveryResult{
				Identity: identity, SessionID: flightID, Generation: generation,
				OK: true, AckBasis: "replayed", At: c.clock.Now(),
			}
			out, err := event.New(
				fmt.Sprintf("%s:replay-delivery-%d", flightID, generation),
				event.TypeDeliveryResult, c.clock.Now(), result)
			if err != nil {
				return err
			}
			out.FlightID = flightID
			if _, err := c.streams.Publish(ctx, gateway.DeliveryStream, out); err != nil {
				return err
			}
			if boarded != nil {
				boarded.mutex.Lock()
				boarded.delivered++
				boarded.mutex.Unlock()
			}
		}
		// Acknowledged to the stream either way: a frame the aircraft would not
		// speak is still a frame it has taken off the queue.
		if err := c.streams.Ack(ctx, stream, gateway.EgressGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

// heard is how many transmissions reached one aeroplane.
func (p *pilot) heard() int {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return p.delivered
}

// generationOf reads the generation off a frame bound for the aircraft.
//
// Zero suppresses the acknowledgement in the shipped client, so it suppresses
// it here too.
func generationOf(envelope event.Envelope) (uint64, string, bool) {
	var out gateway.Egress
	if err := json.Unmarshal(envelope.Payload, &out); err != nil {
		return 0, "", false
	}
	var frame struct {
		Type       string `json:"type"`
		Generation uint64 `json:"generation"`
		Text       string `json:"text"`
	}
	if err := json.Unmarshal(out.Frame, &frame); err != nil {
		return 0, "", false
	}
	if frame.Generation == 0 || !strings.EqualFold(frame.Type, "atc_reply") {
		return 0, "", false
	}
	return frame.Generation, frame.Text, true
}
