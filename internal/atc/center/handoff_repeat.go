package center

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	// handoffRepeatAfter is how long a pilot handed on may stay on this
	// frequency before being told again.
	handoffRepeatAfter = time.Minute
	// handoffRepeats is how many times it is said again before this position
	// stops.
	handoffRepeats = 2
	// handoffUnknownAfter is how long a handoff nobody has reported on stops
	// another: on a busy channel it can still be waiting to be said, and the pilot
	// has not been told to go anywhere. No longer than the second and last call of
	// a centre the pilot has not called (noContactAfter), which is then answered.
	handoffUnknownAfter = 4 * time.Minute
)

// handoffWaiting is a handoff that may still be in line for the channel.
func handoffWaiting(state State, input contract.Input) bool {
	return state.HandedID != "" && input.Since().Sub(state.HandedAt) < handoffUnknownAfter
}

// stillHere is an aircraft this position handed on that is still on its
// frequency, where the handoff named a different one.
func stillHere(state State, input contract.Input) bool {
	return state.handedOnBy(input.Station.ID) && state.Handoff != "" &&
		input.OnFrequency() && state.HandedFrequencyHz != 0 &&
		state.HandedFrequencyHz != input.Station.FrequencyHz
}

// handedHere reports whether this position handed the aircraft to the very
// channel it is now addressed on: the pilot did what they were told, and the
// frequency is somebody else's.
func handedHere(state State, input contract.Input) bool {
	return state.handedOnBy(input.Station.ID) && state.HandedFrequencyHz != 0 &&
		state.HandedFrequencyHz == input.Station.FrequencyHz
}

// backInOwnSky reports a handoff to another centre that no longer stands: the
// aircraft is calling this position from inside its own sky, and no other
// centre's boundary is ahead of it.
//
// A centre hands an aircraft to the next one before the boundary, so a pilot
// who calls back on the old frequency with the boundary a minute ahead is told
// the new one again. One calling from well inside this position's sky, not
// heading for another, was handed on wrongly, and repeating that handoff would
// leave the aircraft with nobody working it.
func (m *Module) backInOwnSky(ctx context.Context, state State, input contract.Input) bool {
	if !enroute(contract.Role(state.HandedTo)) {
		return false
	}
	owner, known := m.owner(ctx, input, input.World.Ownship.AltitudeFtMSL)
	if !known || !mine(owner, input) {
		return false
	}
	_, leaving := m.ahead(ctx, state, input)
	return !leaving
}

// repeatHandoff tells a pilot who did not change frequency to change it.
//
// Said when the aircraft is still here a minute after it heard the handoff: the
// transfer is not complete until the pilot is on the new frequency (FAA JO
// 7110.65 2-1-17).
func (m *Module) repeatHandoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !stillHere(state, input) || state.HandoffRepeats >= handoffRepeats || handoffWaiting(state, input) ||
		state.HandedAt.IsZero() || input.Since().Sub(state.HandedAt) < handoffRepeatAfter {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.sayHandoffAgain(ctx, rec, state, input, true)
	return outcome, true, err
}

// A handoff the pilot never took.
//
// An aircraft in the next centre's sky has its position reports addressed to
// that centre, so the one that handed it on is not asked again and cannot
// repeat the handoff by itself. The receiving controller who has not heard from
// the aircraft tells the one that handed it over, and that controller, who the
// pilot is still listening to, says the frequency again (FAA JO 7110.65
// 2-1-17).

// coordinationNoContact is the centre an aircraft was handed to telling the one
// that handed it that the pilot has not called.
const coordinationNoContact = "center.no_contact"

const (
	// noContactAfter is how long a handed aircraft may go without calling
	// before the centre that sent it is told, and again between calls.
	noContactAfter = 2 * time.Minute
	// noContactCalls bounds how often one handoff is chased.
	noContactCalls = 2
)

// noContact tells the centre that handed this position an aircraft that the
// pilot has not called, where it has been noContactAfter since the handoff,
// or since the last such call. Silent: the pilot is not on this frequency.
func noContact(state State, input contract.Input) (contract.Outcome, bool) {
	from := state.HandedFrom
	if from == "" || from == input.Station.ID || state.Identified || state.handedOnBy(input.Station.ID) ||
		state.HandoffReceivedAt.IsZero() || state.NoContactCalls >= noContactCalls {
		return contract.Outcome{}, false
	}
	since := state.HandoffReceivedAt
	if !state.NoContactAt.IsZero() {
		since = state.NoContactAt
	}
	if input.Since().Sub(since) < noContactAfter {
		return contract.Outcome{}, false
	}
	rec := &recorder{}
	rec.Add(eventNoContactCalled, noContactCalled{At: input.Since()})
	rec.coordinate(coordinationNoContact, contract.RoleCenter, from, handoff{FromStation: input.Station.ID})
	outcome, _ := rec.Silent("center_no_contact_called")
	return outcome, true
}

// noContactHeard is the centre that handed an aircraft on being told the pilot
// never called. If the pilot is still on this position's frequency, the handoff
// is said again, even where handoffRepeats has been reached.
func (m *Module) noContactHeard(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	if !stillHere(state, input) {
		return rec.Silent("center_no_contact_not_on_this_frequency")
	}
	if handoffWaiting(state, input) {
		return rec.Silent("center_no_contact_handoff_not_said_yet")
	}
	return m.sayHandoffAgain(ctx, rec, state, input, true)
}
