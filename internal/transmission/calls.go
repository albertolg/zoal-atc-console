package transmission

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Countries answers the country an operator is registered in, as an ISO
// 3166-1 alpha-3 code: FRA for AFR. It is optional on the Telephony a relay is
// given, as contract.Companies is.
type Countries interface {
	Country(designator string) (string, bool)
}

// CallsConfig tunes the relay.
type CallsConfig struct {
	Consumer string
	event.Pace
	// Freshness is how recently a listener must have reported the channel to
	// be believed still on it.
	Freshness time.Duration
	// CockpitAnnounces is that an AI pilot's cockpit says its own calls
	// (Announce) before making them, so the relay does not say them again.
	CockpitAnnounces bool
	Now              func() time.Time

	// Each of these is optional. With no Settings no real pilot is relayed;
	// with no Places every pilot speaks in an American voice; with no
	// Telephony a callsign is said letter by letter; with no Hearings an AI
	// caller waits on nobody.
	Settings  contract.Settings
	Places    Places
	Telephony contract.Telephony
	Hearings  frequency.Hearings
}

// Calls speaks one pilot's call to the other pilots tuned to the channel it
// was made on (docs/architecture/traffic.md, "The frequency").
//
// The other half of a party line. Every controller transmission already
// reaches every aircraft on its frequency; without this, a real pilot hears
// the tower clear an AI aircraft to land and never hears the AI aircraft
// call. An AI pilot's call is a menu item's sentence, so it is words already,
// and it goes out as an atc_reply in a pilot's voice with no generation, so
// nobody acknowledges it. A real pilot's call is their own words through
// their own recogniser, and is relayed only where an operator has switched
// contract.SettingPilotsHearPilots on.
//
// Only real pilots are spoken to: an AI pilot has no ears, and what it needs
// to know arrives as the controller's transmission.
type Calls struct {
	flights  Listeners
	stream   event.Stream
	settings contract.Settings
	places   Places
	// telephony says a written callsign the way it is said on the radio: a
	// menu's sentence names the aircraft as it is written.
	telephony contract.Telephony
	hearings  frequency.Hearings
	config    CallsConfig
	log       *slog.Logger
}

// NewCalls is the relay.
func NewCalls(flights Listeners, stream event.Stream, cfg CallsConfig, log *slog.Logger) (*Calls, error) {
	if flights == nil || stream == nil {
		return nil, fmt.Errorf("transmission: calls need flights and an event stream")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("transmission: calls consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(32)
	if cfg.Freshness <= 0 {
		cfg.Freshness = flight.DefaultFreshness
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Calls{flights: flights, stream: stream, settings: cfg.Settings, places: cfg.Places,
		telephony: cfg.Telephony, hearings: cfg.Hearings, config: cfg, log: log}, nil
}

func (c *Calls) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: turn.CompletedStream, Group: CallsGroup,
		Consumer: c.config.Consumer, Pace: c.config.Pace,
	}).Follow(ctx, c.stream, event.Each(c.Process))
}

// CallsGroup is the relay's consumer group on the transcript stream.
const CallsGroup = "pilot-calls"

// Process relays one transcript. Nothing about it is retried: a call heard
// late is worse than one not heard, so a failure is logged and the entry
// acknowledged.
func (c *Calls) Process(ctx context.Context, delivery event.Delivery) error {
	ack := func() error { return c.stream.Ack(ctx, turn.CompletedStream, CallsGroup, delivery.EntryID) }
	var completed turn.Completed
	if err := json.Unmarshal(delivery.Event.Payload, &completed); err != nil {
		return ack()
	}
	said := strings.TrimSpace(completed.Transcript.Text)
	channel := completed.Radio.FrequencyHz
	if said == "" || channel == 0 || completed.Source == turn.SourceTyped || completed.Transcript.Datalink {
		// A typed call and a datalink one were never on the air.
		return ack()
	}
	if flight.Simulated(completed.FlightID) && c.config.CockpitAnnounces {
		// Said by its own cockpit before it reached anybody (Announce).
		return ack()
	}
	if !flight.Simulated(completed.FlightID) && !c.realPilotsHeard(ctx) {
		return ack()
	}
	trace := delivery.Event
	// Recorded like any call, so the frequency stays busy until the pilots
	// hearing it have (#1138); nobody waits on it by name.
	_, _ = c.relay(ctx, completed.FlightID, completed.TurnID, channel, said, &trace, true)
	return ack()
}

// Announced is an AI pilot's call as the real pilots on its channel were
// given it: how many were, and the hearing that waits for those whose cockpit
// says when it has played (empty when none does).
type Announced struct {
	Listeners int
	Hearing   string
}

// Announce says an AI pilot's call to the real pilots on its channel before it
// reaches a controller (#1135). On a busy channel a real pilot's speech runs
// behind, and a controller answering a call the pilot listening has not yet
// heard is an answer to a question nobody asked. The cockpit waits on the
// hearing and only then makes the call. id names this call, uniquely.
func (c *Calls) Announce(ctx context.Context, flightID, id string, channel contract.FrequencyHz, said string) (Announced, error) {
	said = strings.TrimSpace(said)
	if said == "" || channel == 0 {
		return Announced{}, nil
	}
	return c.relay(ctx, flightID, id, channel, said, nil, true)
}

// relay speaks a call to every real pilot on its channel. awaited records the
// hearing, named by id: the cockpit of an AI caller waits on it, and the
// channel is busy while it is owed.
func (c *Calls) relay(ctx context.Context, flightID, id string, channel contract.FrequencyHz, said string,
	trace *event.Envelope, awaited bool) (Announced, error) {
	records, err := c.flights.List(ctx)
	if err != nil {
		c.log.Warn("call not shared on the frequency", "flight_id", flightID, "error", err)
		return Announced{}, err
	}
	now := c.config.Now()
	var caller flight.Record
	var listeners []flight.Record
	for _, record := range records {
		if record.ID == flightID {
			caller = record
		}
	}
	for _, record := range flight.Listening(records, flightID, channel, c.config.Freshness, now) {
		if !flight.Simulated(record.ID) {
			listeners = append(listeners, record)
		}
	}
	announced := Announced{Listeners: len(listeners)}
	if awaited {
		announced.Hearing = expect(ctx, c.hearings, id, channel, caller.Site(), Owing(listeners), c.log)
	}
	voice := c.voiceOf(ctx, flightID, caller)
	said = c.onTheRadio(said, caller.Callsign)
	for _, record := range listeners {
		reply := &wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Voice: playable(voice, record),
			FrequencyHz: uint64(channel), Speaker: wire.SpeakerPilot, Text: said}
		owes := announced.Hearing != "" && record.Can(wire.CapabilityHeardAck)
		if owes {
			reply.HeardID = announced.Hearing
		}
		envelope, err := gateway.NewEgressEnvelope(id+":call:"+record.ID, now, record.ID, record.Epoch, reply)
		if err == nil {
			if trace != nil {
				envelope.Trace(*trace)
			}
			_, err = c.stream.Publish(ctx, gateway.EgressStream(record.ID), envelope)
		}
		if err != nil {
			c.log.Warn("call not heard by another aircraft on the frequency",
				"flight_id", record.ID, "caller", flightID, "error", err)
			if owes {
				_ = c.hearings.Heard(context.WithoutCancel(ctx), announced.Hearing, record.ID)
			}
		}
	}
	return announced, nil
}

// onTheRadio is a call with the aircraft's written callsign said as it is on
// the radio: "Ottawa Ground, JZA450, request taxi" is "Ottawa Ground, Jazz
// four fifty, request taxi". Only the whole written callsign is replaced.
func (c *Calls) onTheRadio(said, written string) string {
	written = strings.TrimSpace(written)
	if written == "" {
		return said
	}
	spoken := contract.RadioCallsign(c.telephony, written)
	words := strings.Fields(said)
	for i, word := range words {
		bare := strings.TrimRight(word, ",.;:!?")
		if strings.EqualFold(bare, written) {
			words[i] = spoken + word[len(bare):]
		}
	}
	return strings.Join(words, " ")
}

func (c *Calls) realPilotsHeard(ctx context.Context) bool {
	if c.settings == nil {
		return false
	}
	on, err := c.settings.Enabled(ctx, contract.SettingPilotsHearPilots, "")
	return err == nil && on
}

// voiceOf is a pilot's voice: one with the accent of the operator's country,
// chosen by the flight so one pilot keeps one voice. An Air France crew into
// Montreal speaks French-accented English, and so does one into Toronto. A
// callsign that names no operator (a registration, AC21) or an operator
// published with no country falls back to the field the aircraft is at or
// nearest, the way a station's accent is its place's.
func (c *Calls) voiceOf(ctx context.Context, flightID string, caller flight.Record) int {
	var place Place
	if country, found := c.operatorCountry(caller.Callsign); found {
		place = Place{Country: country}
	} else if c.places != nil && caller.AirportID != "" {
		place = c.places(ctx, caller.AirportID)
	}
	pool := VoicesFor(AccentOf(place))
	sum := fnv.New32a()
	_, _ = sum.Write([]byte("pilot:" + flightID))
	return pool[int(sum.Sum32()%uint32(len(pool)))]
}

// operatorCountry is the country of the operator a written callsign names: its
// first three letters, where a digit follows them, as contract.RadioCallsign
// reads a designator.
func (c *Calls) operatorCountry(written string) (string, bool) {
	countries, ok := c.telephony.(Countries)
	if !ok {
		return "", false
	}
	compact := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(written)))
	if len(compact) < 4 || compact[3] < '0' || compact[3] > '9' {
		return "", false
	}
	for _, r := range compact[:3] {
		if r < 'A' || r > 'Z' {
			return "", false
		}
	}
	return countries.Country(compact[:3])
}
