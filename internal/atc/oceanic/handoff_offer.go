package oceanic

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The handoff protocol (docs/architecture/handoffs.md), Oceanic's side of it:
// an aircraft leaving the area is offered to the next position before the
// pilot is told to contact it, and an offer made to this position is refused
// only where taking the aircraft would mean handing it straight back.

const (
	eventHandoffOffered  = "oceanic.handoff_offered"
	eventHandoffAnswered = "oceanic.handoff_answered"
	// timerHandoffAnswerDue is an offer's own deadline: unanswered by then, the
	// aircraft is transferred anyway.
	timerHandoffAnswerDue = "oceanic.handoff_answer_due"
)

// handoffs is this position's side of the protocol's bookkeeping, under its
// own event and timer names.
var handoffs = contract.HandoffDesk{
	Role: contract.RoleOceanic, Offered: eventHandoffOffered,
	Answered: eventHandoffAnswered, AnswerDue: timerHandoffAnswerDue,
}

// offerFirst is the gate in front of a handoff to a radar position. proceed is
// true when the transfer is to be made now; otherwise handled says whether the
// outcome finishes the activation, or whether the receiver refused it.
func (m *Module) offerFirst(rec *recorder, state State, input contract.Input, next contract.StationView,
	words contract.Words) (outcome contract.Outcome, handled, proceed bool, err error) {

	switch state.Offers.Step(next, input.Since()) {
	case contract.HandoffTransfer:
		return contract.Outcome{}, false, true, nil
	case contract.HandoffKeep:
		return contract.Outcome{}, false, false, nil
	case contract.HandoffWait:
		outcome, err = rec.Silent("oceanic_handoff_offer_outstanding")
		return outcome, true, false, err
	case contract.HandoffOfferFirst:
		// Offered below.
	}
	outcome, err = rec.Silent("oceanic_handoff_offered", handoffs.Offer(&rec.Recorder, input, next, words, false))
	return outcome, true, false, err
}

// transferOffered makes the transfer an accepted, or unanswered, offer was for.
func (m *Module) transferOffered(rec *recorder, state State, input contract.Input, offer contract.PendingOffer) (contract.Outcome, error) {
	if state.HandedTo != "" {
		return rec.Silent("oceanic_already_handed_this_aircraft_on")
	}
	next := contract.StationView{ID: offer.Station, Role: offer.Role, FrequencyHz: offer.FrequencyHz}
	return m.transfer(rec, state, input, next, offer.Instruction())
}

// handleOfferAnswer is the answer to an offer this position made.
func (m *Module) handleOfferAnswer(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	offer, verdict := handoffs.Heard(&rec.Recorder, state.Offers, input)
	switch verdict {
	case contract.HandoffStale:
		return rec.Silent("oceanic_handoff_answer_stale")
	case contract.HandoffRefused:
		return rec.Silent("oceanic_handoff_refused_kept")
	case contract.HandoffAccepted:
		// Transferred below.
	}
	return m.transferOffered(rec, state, input, offer)
}

// offerUnanswered is the answer deadline: silence is not refusal.
func (m *Module) offerUnanswered(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	offer, due := handoffs.Unanswered(&rec.Recorder, state.Offers, input)
	if !due {
		return rec.Silent("oceanic_handoff_offer_already_answered")
	}
	return m.transferOffered(rec, state, input, offer)
}

// answerOffer is this position asked whether it takes an aircraft. It does,
// unless the position whose sky the aircraft is in is the one offering it and
// not this one: the oceanic area starts where the domestic one ends, and an
// aircraft still inside the domestic one is not yet here.
func (m *Module) answerOffer(ctx context.Context, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	back := false
	if event.FromStation != "" {
		if next, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL); known && !mine(next, input) {
			back = next.Is(event.FromStation, event.From)
		}
	}
	handoffs.Reply(&rec.Recorder, input, back)
	if back {
		return rec.Silent("oceanic_handoff_refused_would_hand_back")
	}
	return rec.Silent("oceanic_handoff_accepted")
}
