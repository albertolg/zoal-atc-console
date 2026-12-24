package center

import (
	"context"
	"encoding/json"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The handoff protocol (docs/architecture/handoffs.md), Center's side of it.
//
// A centre offers an aircraft to the next radar position before it moves the
// pilot, and answers the offers made to it. It refuses one only where taking
// the aircraft would mean handing it straight back to the position offering
// it — the loop every guard in handoff.go and pilot.go was written against one
// pair of positions at a time.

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
// position. proceed is true when the transfer is to be made now; otherwise
// handled says whether the returned outcome finishes the activation — an offer
// made, or one still outstanding — or whether the caller carries on working
// the aircraft, because the receiver refused it.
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
		// boundary. Its strip can still carry the initial climb clearance.
		effect := &rec.Coordination[len(rec.Coordination)-1]
		effect.Payload, _ = json.Marshal(handoff{AltitudeFt: m.assignedAltitude(ctx, state, input)})
	}
	if checkIn {
		// The pilot called and is waiting for an answer. "Stand by" is the
		// honest one while the next position is asked.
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
		rec.Add(eventRadarContact, radarContact{Station: input.Station.ID})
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
// It takes it unless its own rules would hand the aircraft straight back to
// the position offering it. That is the only refusal: an aircraft this
// position would pass on to a third is still progress, and an aircraft it
// would keep is its own.
func (m *Module) answerOffer(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	event := *input.Coordination
	var offered handoff
	_ = json.Unmarshal(event.Payload, &offered)
	back := m.wouldHandBack(ctx, state, input, event.From, event.FromStation, offered.AltitudeFt)
	handoffs.Reply(&rec.Recorder, input, back)
	if back {
		return rec.Silent("center_handoff_refused_would_hand_back")
	}
	return rec.Silent("center_handoff_accepted")
}

// wouldHandBack reports whether this position, given the aircraft now, would
// hand it straight back to the position offering it.
//
// It asks the same question the radar asks, of the position as it would be
// once handed the aircraft: handed it by the offering position, and — from
// Departure — handed it out of the terminal area below.
func (m *Module) wouldHandBack(ctx context.Context, state State, input contract.Input, from contract.Role, fromStation string, altitudeFt int) bool {
	ownshipPosition := input.World.Ownship.Position()
	if fromStation == "" || !ownshipPosition.Usable() {
		return false
	}
	trial := state
	trial.HandedTo, trial.Handoff, trial.HandedFrom = "", "", fromStation
	trial.Offers = contract.HandoffOffers{}
	if altitudeFt > 0 {
		trial.DescendVia = false
		trial.Assigned = &Assignment{AltitudeFt: altitudeFt}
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
