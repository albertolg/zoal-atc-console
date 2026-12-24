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
	// stops: a pilot who has not changed after three is not listening here.
	handoffRepeats = 2
)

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
// the new one again. One calling from deep inside this position's sky, heading
// nowhere near another, was handed on wrongly, and a handoff nobody can act on
// is repeated forever. Toronto Center sent ACA122 back to Montreal on its first
// call, before the handoff it had been sent was ever delivered to it, and then
// answered every call for ten minutes with "contact Montreal Center" while the
// aircraft cruised west through Toronto's own sky.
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
// Handed on and still here a minute later, the controller says it again
// (FAA JO 7110.65 2-1-17: the transfer is not complete until the pilot is on
// the new frequency). Out of Chengdu, Kunming handed AC21 on, kept hearing it
// on its own frequency, and went on working it as if nothing had happened —
// and with the aircraft recorded as handed on, it never gave the handoff that
// mattered, to Guangzhou (C65).
func (m *Module) repeatHandoff(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if !stillHere(state, input) || state.HandoffRepeats >= handoffRepeats ||
		state.HandedAt.IsZero() || input.Since().Sub(state.HandedAt) < handoffRepeatAfter {
		return contract.Outcome{}, false, nil
	}
	outcome, err := m.sayHandoffAgain(ctx, rec, state, input, true)
	return outcome, true, err
}

// A handoff the pilot never took.
//
// At 21:18:35 on 28 November Toronto Centre told ACA252 "contact Cleveland
// Center one one eight point six two five". It played in the cockpit, and the
// pilot neither read it back nor changed frequency. Toronto would have said it
// again a minute later (C65), but it was never asked: the aircraft was in
// Cleveland's sky, so every position report went to Cleveland, which saw the
// pilot on another channel 451 times and said nothing. The pilot flew 300
// miles at FL379 on Toronto's 124.025 and called Cleveland 63 miles from
// O'Hare (C92).
//
// The receiving controller who has not heard from an aircraft it was handed
// tells the one that handed it, and that controller, who the pilot is still
// listening to, says the frequency again. The transfer is complete only when
// the pilot is on the new frequency (FAA JO 7110.65 2-1-17).

// coordinationNoContact is the centre an aircraft was handed to telling the
// one that handed it that the pilot has not called (C92).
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
// never called: if the pilot is still on this position's frequency, the
// handoff is said again, whatever C65's own repeats have come to.
func (m *Module) noContactHeard(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	if !stillHere(state, input) {
		return rec.Silent("center_no_contact_not_on_this_frequency")
	}
	return m.sayHandoffAgain(ctx, rec, state, input, true)
}
