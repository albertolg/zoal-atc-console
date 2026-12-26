package aipilot

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// AckBasis is what a delivery result says the acknowledgement rests on: the
// time the words take to say, waited out, with nobody listening.
const AckBasis = "simulated"

// Heard is one transmission addressed to the aircraft, as it arrived.
type Heard struct {
	FlightID    string
	Generation  uint64
	Text        string
	FrequencyHz contract.FrequencyHz
	Elements    []contract.Element
	At          time.Time
}

// Announcement is an AI pilot's call as the real pilots on its channel were
// given it: how many were, and the hearing that waits for the ones whose
// cockpit says when it has played (empty when none does).
type Announcement struct {
	Listeners int
	Hearing   string
}

// Radio is what the pilot has set the aircraft's radios to: the channel it is
// on and the transponder code, zero where the position source's stands.
type Radio struct {
	Tuned  contract.FrequencyHz `json:"tuned"`
	Squawk int                  `json:"squawk,omitempty"`
}

// Radio is where an aircraft's radios are set now.
func (c *Cockpit) Radio(flightID string) (Radio, bool) {
	b, found := c.aboardOrLost(flightID)
	if !found {
		return Radio{}, false
	}
	return Radio{Tuned: contract.FrequencyHz(b.tuned.Load()), Squawk: int(b.squawk.Load())}, true
}

// Tune sets an aircraft's radio.
func (c *Cockpit) Tune(flightID string, channel contract.FrequencyHz) bool {
	b, found := c.aboardOrLost(flightID)
	if !found {
		return false
	}
	b.tuned.Store(uint64(channel))
	return true
}

// Tuned is the channel an aircraft's radio is on.
func (c *Cockpit) Tuned(flightID string) contract.FrequencyHz {
	if b, found := c.aboard(flightID); found {
		return contract.FrequencyHz(b.tuned.Load())
	}
	return 0
}

// Squawk sets an aircraft's transponder to a four-digit code.
func (c *Cockpit) Squawk(flightID, code string) bool {
	b, found := c.aboardOrLost(flightID)
	value, err := strconv.Atoi(code)
	if !found || err != nil || len(code) != 4 {
		return false
	}
	b.squawk.Store(int64(value))
	return true
}

// listen reads the flight's egress through the group the gateway would use,
// because the stream has one legitimate reader and this cockpit is it.
//
// It starts with what the console that flew the aircraft before read and never
// acknowledged. A reply stays unacknowledged while its words are being said, so
// a handover in that window leaves it pending under the old console's name,
// where ReadNew never returns it. An older lease's frame is reported as not
// played, so the controller says it again.
func (c *Cockpit) listen(ctx context.Context, b *boarded) {
	stream := gateway.EgressStream(b.aircraft.FlightID)
	left, err := c.stream.ClaimStale(ctx, stream, gateway.EgressGroup, c.cfg.Consumer, 0, 64)
	if err != nil && ctx.Err() == nil {
		c.log.Warn("ai egress left by the last console not read", "flight_id", b.aircraft.FlightID, "error", err)
	}
	c.heardAll(ctx, b, stream, left)
	for ctx.Err() == nil {
		deliveries, err := c.stream.ReadNew(ctx, stream, gateway.EgressGroup, c.cfg.Consumer, 16, 500*time.Millisecond)
		if err != nil {
			if ctx.Err() == nil {
				c.log.Debug("ai egress read failed", "flight_id", b.aircraft.FlightID, "error", err)
				_ = c.cfg.Sleep(ctx, 250*time.Millisecond)
			}
			continue
		}
		c.heardAll(ctx, b, stream, deliveries)
	}
}

// heardAll hears each frame and acknowledges it. A reply the aircraft left in
// the middle of is not acknowledged, nor is anything after it: the console that
// flies the aircraft on finds them (listen) and reports them not played. An
// acknowledged one would be lost, with the controller waiting for a delivery
// that never comes: UAL436 was cleared for take-off that way on 25 December,
// and stood on the runway for the rest of the flight.
func (c *Cockpit) heardAll(ctx context.Context, b *boarded, stream string, deliveries []event.Delivery) {
	for _, delivery := range deliveries {
		if !c.hear(ctx, b, delivery.Event) {
			return
		}
		if err := c.stream.Ack(context.WithoutCancel(ctx), stream, gateway.EgressGroup, delivery.EntryID); err != nil {
			c.log.Warn("ai egress ack failed", "flight_id", b.aircraft.FlightID, "error", err)
		}
	}
}

// hear takes one frame off the radio. A reply with a generation is spoken
// words the console waits to hear acknowledged: the cockpit waits the time
// they take to say, as a speaker would, and acknowledges. One fenced for an
// older lease never played here, and is reported as not played. It reports
// false for one the aircraft left before it had been said.
func (c *Cockpit) hear(ctx context.Context, b *boarded, envelope event.Envelope) bool {
	var egress gateway.Egress
	if err := json.Unmarshal(envelope.Payload, &egress); err != nil {
		return true
	}
	var reply wire.ATCReply
	if err := json.Unmarshal(egress.Frame, &reply); err != nil {
		return true
	}
	if reply.Type == wire.TypeGUIEvent {
		c.read(b, egress.Frame)
		if egress.Heard != 0 && c.answered != nil {
			c.answered(ctx, b.aircraft.FlightID, egress.Heard)
		}
		return true
	}
	if reply.Type != wire.TypeATCReply || reply.Generation == 0 {
		return true
	}
	played := egress.Epoch == 0 || egress.Epoch == b.lease.Epoch
	if played && reply.Speak && !egress.Unheard {
		// A spoken reply is acknowledged once it has been said. One shown
		// (datalink), or said where no real pilot can hear it, is acknowledged
		// at once.
		started := c.cfg.Now()
		if err := c.cfg.Sleep(ctx, contract.SayingFor(reply.Text)); err != nil {
			return ctx.Err() == nil
		}
		// Every real pilot on the channel must hear it too, and their cockpits
		// may still be saying the transmissions before it.
		if err := c.awaitHearing(ctx, egress.Hearing, contract.FrequencyHz(reply.FrequencyHz), started); err != nil {
			if ctx.Err() != nil {
				return false
			}
			c.log.Debug("ai aircraft could not wait for the frequency", "flight_id", b.aircraft.FlightID, "error", err)
		}
	}
	now := c.cfg.Now()
	if err := c.publish(context.WithoutCancel(ctx), gateway.DeliveryStream, event.TypeDeliveryResult,
		fmt.Sprintf("%s:delivery-%d", b.identity.ConnectionID, reply.Generation), now, b.aircraft.FlightID,
		gateway.DeliveryResult{
			Identity: b.identity, SessionID: b.session, Generation: reply.Generation, OK: played,
			AckBasis: AckBasis, EstimatedDurationMS: uint64(contract.SayingFor(reply.Text).Milliseconds()), At: now,
		}); err != nil {
		c.log.Warn("ai delivery result not published", "flight_id", b.aircraft.FlightID, "error", err)
		return true
	}
	if played && c.cfg.Heard != nil {
		c.cfg.Heard(Heard{FlightID: b.aircraft.FlightID, Generation: reply.Generation, Text: reply.Text,
			FrequencyHz: contract.FrequencyHz(reply.FrequencyHz), Elements: egress.Uplink, At: now})
	}
	return true
}

// awaitHearing waits until every real pilot on channel has heard what a
// hearing names, or can no longer, or the longest wait from started has gone.
func (c *Cockpit) awaitHearing(ctx context.Context, hearing string, channel contract.FrequencyHz, started time.Time) error {
	if hearing == "" || c.cfg.Hearings == nil {
		return nil
	}
	return frequency.AwaitHearing(ctx, c.cfg.Hearings, hearing, started.Add(frequency.LongestHearing),
		func(ctx context.Context, listener string) bool {
			if c.cfg.Listeners == nil {
				return true
			}
			record, found, err := c.cfg.Listeners.Get(ctx, listener)
			if err != nil {
				return true // not known to be gone; the deadline still holds
			}
			return found && (channel == 0 || record.Addressable(channel, flight.DefaultFreshness, c.cfg.Now()))
		}, c.cfg.Now)
}

// read takes a menu off the cockpit's panel feed.
func (c *Cockpit) read(b *boarded, frame json.RawMessage) {
	if c.cfg.Menu == nil {
		return
	}
	var gui wire.GUIEvent
	if err := json.Unmarshal(frame, &gui); err != nil || gui.Event != panel.MenuEvent {
		return
	}
	var menu panel.PilotMenu
	if err := json.Unmarshal(gui.Payload, &menu); err != nil {
		return
	}
	c.cfg.Menu(b.aircraft.FlightID, menu)
}

// Press makes a call by button, through the panel's pilot_call: the door a
// real pilot's press goes through, so it reaches a controller as a menu
// transcript with an ordinal and the radio it was made on.
func (c *Cockpit) Press(ctx context.Context, flightID string, item panel.PilotMenuItem, role contract.Role) error {
	b, found := c.aboard(flightID)
	if !found {
		return fmt.Errorf("aipilot: %s is not aboard", flightID)
	}
	args := map[string]any{
		"key": item.Key, "sentence": item.Sentence, "said": item.Said, "role": string(role),
		"datalink": item.Datalink,
	}
	if c.cfg.Announce == nil || item.Datalink {
		// Datalink is not on the air: nobody listening has anything to hear.
		return c.ask(ctx, b, panel.ActionPilotCall, args)
	}
	return c.announce(ctx, b, item, args)
}

// announce says a call on the air and makes it once the real pilots on the
// channel have heard it: on a busy channel a real pilot's cockpit may still be
// saying what came before it. The call is made at once where nobody real is
// listening, or where it could not be said to them; otherwise it waits in the
// background, so one pilot's wait holds up no other's press.
func (c *Cockpit) announce(ctx context.Context, b *boarded, item panel.PilotMenuItem, args map[string]any) error {
	said := strings.TrimSpace(item.Sentence)
	if said == "" {
		said = item.Label
	}
	channel := contract.FrequencyHz(b.tuned.Load())
	args["frequency_hz"] = uint64(channel)
	id := fmt.Sprintf("%s:call-%d", b.identity.ConnectionID, b.calls.Add(1))
	started := c.cfg.Now()
	announced, err := c.cfg.Announce(ctx, b.aircraft.FlightID, id, channel, said)
	if err != nil {
		c.log.Debug("ai call not said on the frequency first", "flight_id", b.aircraft.FlightID, "error", err)
	}
	if err != nil || announced.Listeners == 0 {
		return c.ask(ctx, b, panel.ActionPilotCall, args)
	}
	flying := b.flying
	if flying == nil {
		flying = context.WithoutCancel(ctx)
	}
	go func() {
		// The words take as long to say for a pilot whose cockpit does not
		// answer as for one that does.
		if err := c.cfg.Sleep(flying, contract.SayingFor(said)); err != nil {
			return
		}
		if err := c.awaitHearing(flying, announced.Hearing, channel, started); err != nil && flying.Err() != nil {
			return
		}
		if err := c.ask(flying, b, panel.ActionPilotCall, args); err != nil && flying.Err() == nil {
			c.log.Warn("ai call not made after it was said", "flight_id", b.aircraft.FlightID, "key", item.Key, "error", err)
		}
	}()
	return nil
}

// AskMenu asks the position on the aircraft's channel for its menu, as a
// cockpit's panel does when it opens or the pilot retunes. The menu arrives
// on the egress, through the Menu hook.
func (c *Cockpit) AskMenu(ctx context.Context, flightID string) error {
	b, found := c.aboard(flightID)
	if !found {
		return fmt.Errorf("aipilot: %s is not aboard", flightID)
	}
	return c.ask(ctx, b, panel.ActionPilotMenu, map[string]any{})
}

// ask is one panel request from the aircraft, on the radio it is tuned to.
func (c *Cockpit) ask(ctx context.Context, b *boarded, action string, args map[string]any) error {
	tuned := b.tuned.Load()
	if said, ok := args["frequency_hz"].(uint64); ok && said != 0 {
		// A call announced on the air is made on the channel it was said on.
		tuned = said
	}
	args["transmit_com"], args["frequency_hz"] = 1, tuned
	payload, err := json.Marshal(args)
	if err != nil {
		return err
	}
	now := c.cfg.Now()
	id := b.request.Add(1)
	return c.publish(ctx, gateway.PanelStream, event.TypePanelRequest,
		fmt.Sprintf("%s:%s-%d", b.identity.ConnectionID, action, id), now, b.aircraft.FlightID, gateway.PanelRequest{
			Identity: b.identity, Epoch: b.lease.Epoch, RequestID: id, Action: action, Payload: payload,
			Radio: turn.RadioCapture{TransmitCOM: 1, FrequencyHz: contract.FrequencyHz(tuned), ObservedAt: now, Certain: true},
			At:    now,
		})
}
