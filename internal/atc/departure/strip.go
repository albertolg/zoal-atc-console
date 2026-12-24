package departure

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The clearance this aircraft is departing under, as the position that issued
// it wrote it down.
//
// Two things this controller was doing without it. It identified aircraft by
// one story only — a target near a field it has been tracking since the gate —
// and asked anybody further out where they were, when the answer was on the
// board. And it took the altitude the pilot reported on check-in as the level
// they were climbing to, which is hearsay about somebody else's clearance when
// the clearance itself is a fact.

// cleared is the strip this flight is departing under, when there is one.
//
// A strip issued at another field is not read. It is a real clearance and it is
// somebody else's departure — an earlier leg, or an aircraft that flew here —
// and neither its code nor its level is about the aircraft in front of this
// position now.
func (m *Module) cleared(ctx context.Context, input contract.Input) (contract.Strip, bool) {
	if m.strips == nil {
		return contract.Strip{}, false
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found {
		// A board that cannot be read costs this controller the clearance, not
		// the aircraft. Everything below has an answer without one.
		return contract.Strip{}, false
	}
	if !strip.IssuedFrom(input.Station.Facility) {
		return contract.Strip{}, false
	}
	return strip, true
}

// squawkingAssignedCode reports whether the target is displaying the code the
// clearance assigned it.
//
// FAA JO 7110.65 5-3-1 b identifies an aircraft by observing a target
// displaying the discrete code it was assigned, and it is a whole method rather
// than a corroboration of the other one: it holds where the departure story
// does not, which is exactly the aircraft that checks in late and far out.
func squawkingAssignedCode(strip contract.Strip, ownship contract.AircraftState) bool {
	assigned := strings.TrimSpace(strip.SquawkCode)
	if assigned == "" || ownship.SquawkCode <= 0 {
		// Zero is the simulator reporting no code, which is not the same as
		// squawking zero, and never matches an assignment.
		return false
	}
	return assigned == fmt.Sprintf("%04d", ownship.SquawkCode)
}

// goingTo is the level the flight is working toward: the strip's cruise when
// it carries one, and otherwise its level, because a cruise of zero means the
// two are the same (contract.Strip). That second half is the climb-via-SID
// strip, whose level is the expected cruise and whose cruise is unset —
// DAL1500 out of Atlanta, "climb via SID, expect flight level three five
// zero", climbed to the top of the terminal area and never handed on from
// there for want of a number this already had (P51).
func goingTo(strip contract.Strip) int {
	if strip.CruiseAltitudeFt > 0 {
		return strip.CruiseAltitudeFt
	}
	return strip.AltitudeFt
}

// goingTo is the level the flight is working toward, from the best record of
// it there is: the strip, and with no strip on the board, the higher of what
// the pilot asked this position for and the cruise they filed (P52).
//
// The controller assigns and the pilot requests (FAA JO 7110.65 4-3-2e:
// "assign the altitude requested by the pilot", or one as near to it as
// possible with what to expect), so a request is not a clearance. It is the
// number that says the aircraft has further to go than this position can take
// it, which is all topOfClimb asks.
func (m *Module) goingTo(ctx context.Context, state State, input contract.Input) int {
	if strip, onTheBoard := m.cleared(ctx, input); onTheBoard {
		return goingTo(strip)
	}
	level := state.RequestedAltitudeFt
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found &&
			(strings.TrimSpace(plan.Origin) == "" || strings.EqualFold(plan.Origin, input.Station.Facility)) {
			level = max(level, int(plan.CruiseAltitudeFt))
		}
	}
	return level
}

// clearedAltitude is the level on the strip, which is what the aircraft is
// actually cleared to. Zero when there is no strip or it carries no level.
func clearedAltitude(strip contract.Strip, found bool) int {
	if !found || !strip.Cleared() || strip.ClimbVia || strip.PublishedClimb {
		return 0
	}
	return strip.AltitudeFt
}
