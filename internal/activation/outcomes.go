package activation

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func (w *Worker) followOutcomes(ctx context.Context, role contract.Role) error {
	stream := atcruntime.ControllerOutcomeStream(role)
	return (&event.Subscription{
		Stream: stream, Group: ConsumerGroup,
		Consumer: w.config.Consumer + "-" + string(role), Pace: w.config.Pace, Log: w.log,
	}).Follow(ctx, w.stream, event.Each(func(ctx context.Context, delivery event.Delivery) error {
		return w.Outcome(ctx, stream, delivery)
	}))
}

// Outcome carries one committed controller outcome.
//
// It is idempotent, because the same outcome may be delivered again: a timer is
// replaced rather than added, and a coordination input's event ID derives from
// the turn that produced it, so the receiving controller recognises a repeat.
func (w *Worker) Outcome(ctx context.Context, stream string, delivery event.Delivery) error {
	if delivery.Event.Type != event.TypeControllerOutcome {
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}
	var outcome atcruntime.OutcomeEvent
	if err := json.Unmarshal(delivery.Event.Payload, &outcome); err != nil {
		w.log.Error("undecodable controller outcome", "stream", stream, "error", err)
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}
	if outcome.FlightID == "" || outcome.Role == "" {
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}

	if err := w.note(ctx, outcome); err != nil {
		return err
	}
	if err := w.awaiting(ctx, outcome); err != nil {
		return err
	}
	for _, change := range outcome.Outcome.Timers {
		timer := Timer{
			FlightID: outcome.FlightID, Role: outcome.Role,
			ID: change.ID, Kind: change.Kind, Deadline: change.Deadline,
			ArmedAtTurn: change.ArmedAtTurn,
			Station:     outcome.StationID, Facility: outcome.Facility,
			Version: outcome.StateVersion,
		}
		if err := timer.Validate(); err != nil {
			w.log.Warn("controller scheduled an unusable timer",
				"role", outcome.Role, "flight_id", outcome.FlightID, "error", err)
			continue
		}
		var err error
		if change.Cancel {
			err = w.timers.Cancel(ctx, timer)
		} else {
			err = w.timers.Schedule(ctx, timer)
		}
		if err != nil {
			return err
		}
	}
	for index, effect := range outcome.Outcome.Coordination {
		if err := w.carry(ctx, delivery.Event, outcome, index, effect); err != nil {
			return err
		}
	}
	return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
}

// note records that this role is working this aircraft, and from which
// position. That decides who hears about the aircraft moving, including after
// it has flown beyond its field.
//
// Every committed outcome shows it, but one that did nothing does not take the
// aircraft from the position the pilot is talking to. A report placed with the
// position they have just left is still answered, with silence, after the new
// one has spoken.
//
// The end of a session records no position either. The runtime commits it once
// at every position still holding a record of the flight, after Ended has
// forgotten them, and any of them would hold the next flight.
func (w *Worker) note(ctx context.Context, outcome atcruntime.OutcomeEvent) error {
	facility, stationID := outcome.Facility, outcome.StationID
	if endedSession(&outcome) {
		facility, stationID = "", ""
	}
	if stationID != "" && didNothing(&outcome.Outcome) {
		elsewhere, err := w.facts.talkingToAnother(ctx, outcome.FlightID, outcome.Role, stationID)
		if err != nil {
			return err
		}
		if elsewhere {
			// The role still hears about the aircraft; its position stays.
			facility, stationID = "", ""
		}
	}
	return w.interest.Note(ctx, outcome.FlightID, outcome.Role, facility, stationID)
}

// endedSession reports an outcome of the input Ended wrote. It goes by the ID
// that input was given, because each role records an ended session in its own
// way and Delivery may record nothing.
func endedSession(outcome *atcruntime.OutcomeEvent) bool {
	return strings.HasSuffix(outcome.InputEventID, endedSuffix(outcome.Role))
}

// didNothing is an outcome that said nothing, recorded nothing and asked
// nobody anything. A position that takes an aircraft without a word, such as
// one accepting a handoff or expecting an arrival, records that it did.
func didNothing(outcome *contract.Outcome) bool {
	return outcome.Transmission == nil && len(outcome.Events) == 0 &&
		len(outcome.Coordination) == 0 && len(outcome.Queries) == 0
}

// carry puts one controller's coordination in front of another controller,
// normally about the same flight. It does not read the payload, which belongs
// to the two roles that agreed on its shape.
func (w *Worker) carry(ctx context.Context, decided event.Envelope, outcome atcruntime.OutcomeEvent, index int, effect contract.CoordinationEffect) error {
	if err := effect.To.Validate(); err != nil {
		w.log.Warn("coordination addressed to an unknown role",
			"from", outcome.Role, "to", effect.To, "flight_id", outcome.FlightID)
		return nil
	}
	flightID := outcome.FlightID
	if effect.FlightID != "" {
		if effect.To != outcome.Role || handoff(effect.Kind) {
			// About another aircraft, a position may only tell itself. One
			// controller deciding about another role's aircraft would couple
			// controllers that must stay independent.
			w.log.Warn("coordination about another flight addressed beyond its own role",
				"from", outcome.Role, "to", effect.To, "flight_id", outcome.FlightID,
				"about", effect.FlightID, "kind", effect.Kind)
			return nil
		}
		flightID = effect.FlightID
	}
	var channel contract.FrequencyHz
	if handoff(effect.Kind) {
		// Recorded whether or not the receiver can be placed yet: the pilot is
		// on their way to it either way, and routing needs to know which of
		// two roles sharing a channel they were sent to.
		channel = namedChannel(outcome.Outcome)
		if err := w.interest.Handed(ctx, outcome.FlightID, effect.To, effect.StationID, channel, outcome.DecidedAt); err != nil {
			return err
		}
	}
	var input contract.Input
	ready := false
	if effect.StationID != "" && positional(effect.Kind) {
		// The handoff protocol is between two positions, not two roles: an
		// offer is for the position the pilot would be sent to, and its answer
		// for the position that made it (docs/architecture/handoffs.md). An
		// inquiry is the same: Center may ask the destination's approach while
		// the aircraft is far from it, and the answer is for the centre that
		// asked (docs/architecture/lookups.md).
		named, found, err := w.facts.position(ctx, flightID, effect.To, effect.StationID,
			outcome.Facility, effect.ChannelHz)
		if err != nil {
			return err
		}
		input, ready = named, found
	}
	if !ready && handoff(effect.Kind) && effect.StationID != "" {
		named, found, err := w.facts.assembleNamed(ctx, flightID, effect.To, effect.StationID, outcome.Facility, channel)
		if err != nil {
			return err
		}
		input, ready = named, found
	}
	if !ready {
		resolved, found, err := w.facts.assemble(ctx, flightID, effect.To)
		if err != nil {
			return err
		}
		input, ready = resolved, found
	}
	if !ready && handoff(effect.Kind) {
		// A handoff is delivered whether or not the next controller can be
		// placed yet, for example while the aircraft is still inside the
		// terminal area. It asks nothing of them; it tells them an aircraft is
		// coming to them, and they record it. Dropped, the receiver would treat
		// the pilot's first call as a stranger's.
		input = contract.Input{
			Flight:  contract.FlightView{ID: outcome.FlightID},
			Station: contract.StationView{Role: effect.To},
		}
		ready = true
	}
	if !ready {
		// Nobody works that role near this aircraft. The controller that asked
		// has its own answer for silence, such as Ground leaving the aircraft
		// holding short, so no station is invented.
		w.log.Info("nobody staffs the role this coordination is addressed to",
			"from", outcome.Role, "to", effect.To, "flight_id", outcome.FlightID, "kind", effect.Kind)
		return nil
	}
	input.EventID = outcome.InputEventID + ":coordination:" + strconv.Itoa(index)
	input.Kind = contract.InputCoordination
	input.OccurredAt = w.config.Now()
	input.Coordination = &contract.CoordinationEvent{
		Kind: effect.Kind, From: effect.From, To: effect.To, Payload: effect.Payload,
		FromStation: outcome.StationID, Offer: effect.Offer,
	}
	if err := w.publish(ctx, input, decided); err != nil {
		return err
	}
	w.log.Info("coordination carried",
		"from", outcome.Role, "to", effect.To, "kind", effect.Kind,
		"flight_id", flightID, "station", input.Station.ID)
	return nil
}

// handoff reports a coordination that hands an aircraft to another role: a
// fact for the receiver to record, not a question it has to answer from where
// the aircraft is.
func handoff(kind string) bool {
	return strings.HasSuffix(kind, ".handoff")
}

// positional is a coordination addressed to one position rather than to
// whoever works the role near the aircraft.
func positional(kind string) bool {
	switch kind {
	case contract.CoordinationHandoffOffer, contract.CoordinationHandoffAccepted, contract.CoordinationHandoffRefused,
		contract.CoordinationInquiry, contract.CoordinationInquiryAnswer:
		return true
	}
	return false
}

// awaiting keeps the readback record in step with what was just committed. Any
// instruction that needs a readback starts a wait, reminders and corrections
// included. A role that answers a pilot's transcript with silence has accepted
// the readback and ends its own wait. Anything it says back, such as "say
// again", keeps the wait.
func (w *Worker) awaiting(ctx context.Context, outcome atcruntime.OutcomeEvent) error {
	if said := outcome.Outcome.Transmission; said != nil && said.RequiresReadback {
		return w.interest.Awaiting(ctx, outcome.FlightID, outcome.Role, said.FrequencyHz)
	}
	if outcome.Outcome.Transmission == nil && strings.HasSuffix(outcome.InputEventID, ":transcript") {
		return w.interest.Answered(ctx, outcome.FlightID, outcome.Role)
	}
	return nil
}

// namedChannel is the frequency a handoff transmission told the pilot to call
// on, including when it names the channel they are already on.
func namedChannel(outcome contract.Outcome) contract.FrequencyHz {
	if outcome.Transmission == nil {
		return 0
	}
	channels := contract.FrequenciesSaid(outcome.Transmission.Text)
	for _, said := range channels {
		if said != outcome.Transmission.FrequencyHz {
			return said
		}
	}
	if len(channels) > 0 {
		return channels[0]
	}
	return 0
}
