package center

import (
	"context"
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The handoff protocol (docs/architecture/handoffs.md), Center's side of it.
//
// A centre offers an aircraft to the next radar position before it moves the
// pilot, and answers the offers made to it. It refuses one only where it would
// hand the aircraft straight back to the position offering it.

const (
	eventHandoffOffered  = "center.handoff_offered"
	eventHandoffAnswered = "center.handoff_answered"
	// timerHandoffAnswerDue is the offer's own deadline: unanswered by then,
	// the aircraft is transferred anyway.
	timerHandoffAnswerDue = "center.handoff_answer_due"
)

// handoffs is this position's side of the protocol's bookkeeping, under its
// own event and timer names.
var handoffs = contract.HandoffDesk{
	Role: contract.RoleCenter, Offered: eventHandoffOffered,
	Answered: eventHandoffAnswered, AnswerDue: timerHandoffAnswerDue,
}

// offerFirst is the gate in front of every handoff Center makes to a radar
// position. proceed is true when the transfer is to be made now. Otherwise
// handled is true when the returned outcome finishes the activation (an offer
// made, or one still outstanding), and false when the receiver refused the
// aircraft and the caller carries on working it.
func (m *Module) offerFirst(ctx context.Context, rec *recorder, state State, input contract.Input, next contract.StationView,
	words contract.Words, checkIn bool) (outcome contract.Outcome, handled, proceed bool, err error) {

	switch state.Offers.Step(next, input.Since()) {
	case contract.HandoffTransfer:
		return contract.Outcome{}, false, true, nil
	case contract.HandoffKeep:
		return contract.Outcome{}, false, false, nil
	case contract.HandoffWait:
		if checkIn {
			outcome, err = rec.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
			return outcome, true, false, err
		}
		outcome, err = rec.Silent("center_handoff_offer_outstanding")
		return outcome, true, false, err
	case contract.HandoffOfferFirst:
		// Asked below, before anything is said to the pilot.
	}
	due := handoffs.Offer(&rec.Recorder, input, next, words, checkIn)
	if next.Role == contract.RoleCenter {
		// The receiver needs the same cleared level to check a vertical
		// boundary, and whether the aircraft was brought down to it. Its strip
		// can still carry the initial climb clearance.
		effect := &rec.Coordination[len(rec.Coordination)-1]
		level := m.assignedAltitude(ctx, state, input)
		effect.Payload, _ = json.Marshal(handoff{AltitudeFt: level, Lowered: loweredTo(state, level)})
	}
	if checkIn {
		// The pilot called and is waiting for an answer while the next position
		// is asked.
		outcome, err = rec.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign), due)
		return outcome, true, false, err
	}
	outcome, err = rec.Silent("center_handoff_offered", due)
	return outcome, true, false, err
}

// transfer is the handoff itself, once the receiver has the aircraft, with the
// words its offer was made with.
func (m *Module) transfer(ctx context.Context, rec *recorder, state State, input contract.Input,
	offer contract.PendingOffer) (contract.Outcome, error) {

	if !input.OnFrequency() {
		// Accepted, and this activation cannot reach the pilot. The acceptance
		// stands, and the next radar activation makes the transfer.
		return rec.Silent("center_handoff_accepted_awaiting_radar")
	}
	to := contract.StationView{ID: offer.Station, Role: offer.Role, FrequencyHz: offer.FrequencyHz}
	return m.handOver(ctx, rec, state, input, to, contract.Phrase{Text: offer.Words, Said: offer.Said})
}

// handleOfferAnswer is the receiver's answer to an offer this position made.
func (m *Module) handleOfferAnswer(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	offer, verdict := handoffs.Heard(&rec.Recorder, state.Offers, input)
	switch verdict {
	case contract.HandoffStale:
		return rec.Silent("center_handoff_answer_stale")
	case contract.HandoffAccepted:
		return m.transfer(ctx, rec, state, input, offer)
	case contract.HandoffRefused:
		// The aircraft stays here, below.
	}
	if offer.CheckIn && input.OnFrequency() {
		// The pilot was told to stand by while the next position was asked,
		// and the next position does not take them: they are this one's.
		rec.Add(eventRadarContact, radarContact{Station: input.Station.ID, ID: input.TransmissionID()})
		return rec.instruct(input, contract.CategoryAdvisory, radarContactWords(input.Flight.Callsign, input.Station.Standard()),
			contract.Identified())
	}
	return rec.Silent("center_handoff_refused_kept")
}

// offerUnanswered is the answer deadline: silence is not refusal, and the
// aircraft is transferred.
func (m *Module) offerUnanswered(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	offer, due := handoffs.Unanswered(&rec.Recorder, state.Offers, input)
	if !due {
		return rec.Silent("center_handoff_offer_already_answered")
	}
	return m.transfer(ctx, rec, state, input, offer)
}

// answerOffer is this position asked whether it takes an aircraft.
//
// It takes it unless its own rules would hand the aircraft straight back to the
// position offering it. An aircraft it would pass on to a third position is
// still taken.
func (m *Module) answerOffer(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	var offered handoff
	_ = json.Unmarshal(event.Payload, &offered)
	back := m.wouldHandBack(ctx, state, input, event.From, event.FromStation, offered)
	handoffs.Reply(&rec.Recorder, input, back)
	if back {
		return rec.Silent("center_handoff_refused_would_hand_back")
	}
	return rec.Silent("center_handoff_accepted")
}

// wouldHandBack reports whether this position, given the aircraft now, would
// hand it straight back to the position offering it.
//
// It asks the question the radar asks (nextOwner), with the state as it would
// be after the handoff: handed over by the offering position and, from
// Departure, out of the terminal area below.
func (m *Module) wouldHandBack(ctx context.Context, state State, input contract.Input, from contract.Role, fromStation string, offered handoff) bool {
	ownshipPosition := input.World.Ownship.Position()
	if fromStation == "" || !ownshipPosition.Usable() {
		return false
	}
	trial := state
	trial.HandedTo, trial.Handoff, trial.HandedFrom = "", "", fromStation
	trial.Offers = contract.HandoffOffers{}
	if offered.AltitudeFt > 0 {
		trial.DescendVia = false
		trial.Assigned = &Assignment{AltitudeFt: offered.AltitudeFt, Lowered: offered.Lowered}
	}
	if from == contract.RoleDeparture {
		trial.LastCoordination = departureHandoff
	}
	next, handing := m.nextOwner(ctx, trial, input)
	if !handing || handedUpToHere(trial, next) {
		return false
	}
	return next.Is(fromStation, from)
}
