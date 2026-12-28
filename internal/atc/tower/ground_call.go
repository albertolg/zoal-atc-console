package tower

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "Contact Ground", until something says the pilot heard it.
//
// The aircraft is Ground's from then on, and Ground may not speak to it while it is
// on this frequency. So a pilot who never heard the call has nobody, and only this
// position can say it again (FAA JO 7110.65 2-1-17).

const (
	// groundCallUnknownAfter is how long one with no result stops another: on a busy
	// channel it can still be waiting to be said.
	groundCallUnknownAfter = 4 * time.Minute
	// groundCallStands is how long one said again may wait for the channel. The pilot
	// may have been sent back here for another runway by then, and would go off to
	// Ground from it.
	groundCallStands = 30 * time.Second
	// groundCallRepeats is how often it is said again to a pilot who stays here.
	groundCallRepeats = 2
)

const (
	eventGroundCallRepeated = "tower.ground_call_repeated"
	eventGroundCallSettled  = "tower.ground_call_settled"
)

// GroundCall is a "contact Ground" not known to have been heard.
type GroundCall struct {
	// Said are the transmissions of it that nothing has been heard of.
	Said []string `json:"said,omitempty"`
	// Since is when it was first said, and At the last time.
	Since time.Time `json:"since"`
	At    time.Time `json:"at"`
	// Repeats is how often it was said again, without those dropped unsaid.
	Repeats uint8 `json:"repeats,omitempty"`
}

type groundCallRepeated struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
}

// groundCallSettled is what became of one transmission of it.
type groundCallSettled struct {
	ID    string `json:"id"`
	Heard bool   `json:"heard,omitempty"`
	// Unsaid is one dropped before it was said.
	Unsaid bool `json:"unsaid,omitempty"`
}

// groundCallOwed reports an aircraft on the ground here that was sent to Ground on
// another channel, and has not heard so as far as this position can tell.
func groundCallOwed(state State, input contract.Input) bool {
	call := state.GroundCall
	return call != nil && state.HandedTo == string(contract.RoleGround) && state.Handoff != "" &&
		state.HandedToHz != 0 && state.HandedToHz != input.Station.FrequencyHz &&
		input.OnFrequency() && input.World.Ownship.OnGround && call.Repeats < groundCallRepeats &&
		(len(call.Said) == 0 || input.Since().Sub(call.At) >= groundCallUnknownAfter)
}

// repeatGroundCall says it again, from the first one's place in line.
func repeatGroundCall(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	rec.Add(eventGroundCallRepeated, groundCallRepeated{ID: input.TransmissionID(), At: input.Since()})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, kept(state.Handoff, state.HandoffSaid), state.handoffElements())
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = input.Since().Add(groundCallStands)
	outcome.Transmission.OwedSince = state.GroundCall.Since
	return outcome, nil
}

// groundCallResult is word of one. The next report says it again if it was not heard.
// The second return is false for the result of any other transmission.
func groundCallResult(rec *recorder, state State, result contract.DeliveryResult) (contract.Outcome, bool, error) {
	if state.GroundCall == nil || !slices.Contains(state.GroundCall.Said, result.TransmissionID) {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventGroundCallSettled, groundCallSettled{
		ID: result.TransmissionID, Heard: result.Delivered,
		Unsaid: !result.Delivered && result.Reason == contract.DeliveryStale,
	})
	outcome, err := rec.Silent("tower_ground_call_settled")
	return outcome, true, err
}

// groundCalled is a hand-off recorded as something the pilot has to hear. One with
// nothing said is not.
func groundCalled(payload handedOff) *GroundCall {
	if payload.To != contract.RoleGround || payload.ID == "" {
		return nil
	}
	return &GroundCall{Said: []string{payload.ID}, Since: payload.At, At: payload.At}
}

func (s *State) groundCallRepeated(repeated groundCallRepeated) {
	if s.GroundCall == nil {
		return
	}
	call := *s.GroundCall
	call.Said, call.At = append(slices.Clone(call.Said), repeated.ID), repeated.At
	call.Repeats++
	s.GroundCall = &call
}

func (s *State) groundCallSettled(settled groundCallSettled) {
	if s.GroundCall == nil {
		return
	}
	if settled.Heard {
		s.GroundCall = nil
		return
	}
	call := *s.GroundCall
	call.Said = without(call.Said, settled.ID)
	if settled.Unsaid && call.Repeats > 0 {
		call.Repeats--
	}
	s.GroundCall = &call
}
