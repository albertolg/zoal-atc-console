package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The handoff protocol (docs/architecture/handoffs.md), Departure's side of it:
// an aircraft is offered to the next radar position before the pilot is told
// to contact it, and an offer made to this position is refused only where
// taking the aircraft would mean handing it straight back.

const (
	eventHandoffOffered  = "departure.handoff_offered"
	eventHandoffAnswered = "departure.handoff_answered"
	// timerHandoffAnswerDue is an offer's own deadline: unanswered by then, the
	// aircraft is transferred anyway.
	timerHandoffAnswerDue = "departure.handoff_answer_due"
)

// handoffs is this position's side of the protocol's bookkeeping, under its
// own event and timer names.
var handoffs = contract.HandoffDesk{
	Role: contract.RoleDeparture, Offered: eventHandoffOffered,
	Answered: eventHandoffAnswered, AnswerDue: timerHandoffAnswerDue,
}

// offerFirst is the gate in front of every handoff to a radar position.
// proceed is true when the transfer is to be made now; otherwise handled says
// whether the outcome finishes the activation, or whether the caller carries
// on working an aircraft the receiver refused.
func (m *Module) offerFirst(rec *recorder, state State, input contract.Input, next contract.StationView,
	words contract.Words) (outcome contract.Outcome, handled, proceed bool, err error) {

	switch state.Offers.Step(next, input.Since()) {
	case contract.HandoffTransfer:
		return contract.Outcome{}, false, true, nil
	case contract.HandoffKeep:
		return contract.Outcome{}, false, false, nil
	case contract.HandoffWait:
		outcome, err = rec.Silent("departure_handoff_offer_outstanding")
		return outcome, true, false, err
	case contract.HandoffOfferFirst:
		// Offered below.
	}
	outcome, err = rec.Silent("departure_handoff_offered", handoffs.Offer(&rec.Recorder, input, next, words, false))
	return outcome, true, false, err
}

// transferOffered makes the transfer an accepted, or unanswered, offer was for.
func (m *Module) transferOffered(rec *recorder, state State, input contract.Input, offer contract.PendingOffer) (contract.Outcome, error) {
	if state.HandedTo != "" {
		return rec.Silent("departure_handed_on")
	}
	if !input.OnFrequency() {
		// Accepted, and this activation cannot reach the pilot. The acceptance
		// stands, and the next radar activation makes the transfer.
		return rec.Silent("departure_handoff_accepted_awaiting_radar")
	}
	next := contract.StationView{ID: offer.Station, Role: offer.Role, FrequencyHz: offer.FrequencyHz}
	return m.transferTo(rec, state, input, next, offer.Instruction())
}

// handleOfferAnswer is the answer to an offer this position made.
func (m *Module) handleOfferAnswer(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	offer, verdict := handoffs.Heard(&rec.Recorder, state.Offers, input)
	switch verdict {
	case contract.HandoffStale:
		return rec.Silent("departure_handoff_answer_stale")
	case contract.HandoffRefused:
		return rec.Silent("departure_handoff_refused_kept")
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
		return rec.Silent("departure_handoff_offer_already_answered")
	}
	return m.transferOffered(rec, state, input, offer)
}

// answerOffer is this position asked whether it takes an aircraft. It does,
// unless the position it would hand the aircraft to now is the one offering
// it.
func (m *Module) answerOffer(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	back := false
	if m.airspace != nil && event.FromStation != "" {
		trial := state
		trial.HandedTo, trial.Handoff, trial.Offers = "", "", contract.HandoffOffers{}
		if next, handing := m.nextPosition(ctx, trial, input); handing {
			back = next.Is(event.FromStation, event.From)
		}
	}
	handoffs.Reply(&rec.Recorder, input, back)
	if back {
		return rec.Silent("departure_handoff_refused_would_hand_back")
	}
	return rec.Silent("departure_handoff_accepted")
}
