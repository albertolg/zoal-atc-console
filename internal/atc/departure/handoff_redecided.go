package departure

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// handOnFromHere decides again, from where the aircraft is now and how high,
// who a pilot this position already handed on should be talking to.
//
// A handoff is said for the sky the aircraft was in when it was given. Off
// Vancouver, Boundary Bay Departure sent ACA252 to Victoria Approach at 7,200
// feet; three minutes later the pilot called it again at 16,000 feet, in the
// centre's sky, and was told "contact Victoria Intl Approach" a second time,
// an approach controller for an aircraft climbing to FL360. Where the position
// the aircraft belongs with now is on another channel, the old handoff is
// withdrawn and the aircraft handed on to that one. Otherwise handled is false
// and the handoff already given is repeated.
func (m *Module) handOnFromHere(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	fresh, elsewhere := m.worksElsewhere(ctx, state, input)
	if !elsewhere {
		return contract.Outcome{}, false, nil
	}
	before := rec.Mark()
	rec.Add(eventHandoffWithdrawn, handoffWithdrawn{HandoffHz: state.HandoffHz})
	outcome, handled, err := m.handoff(ctx, rec, fresh, input)
	if err != nil || handled {
		return outcome, true, err
	}
	// Nothing to hand on to after all: the handoff already given stands.
	rec.Rewind(before)
	return contract.Outcome{}, false, nil
}

// worksElsewhere reports that the position the aircraft belongs with now is on
// neither the channel it was handed to nor this one, with the record as it is
// without that handoff.
func (m *Module) worksElsewhere(ctx context.Context, state State, input contract.Input) (State, bool) {
	if state.HandoffHz == 0 || diverting(state) {
		// An emergency was sent to the field it is landing at, and stays sent.
		return state, false
	}
	fresh := state
	fresh.withdrawHandoff()
	next, found := m.nextPosition(ctx, fresh, input)
	return fresh, found && next.ElsewhereThan(state.HandoffHz, input.Station.FrequencyHz)
}
