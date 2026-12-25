package departure

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The clearance this aircraft is departing under, as the position that issued
// it wrote it down. It gives the assigned code, which identifies aircraft too
// far out to be identified as departures, and the cleared level, which is more
// reliable than the pilot's report on check-in.

// cleared is the strip this flight is departing under, when there is one. A
// strip issued at another field is somebody else's departure, such as an
// earlier leg, and is not read.
func (m *Module) cleared(ctx context.Context, input contract.Input) (contract.Strip, bool) {
	if m.strips == nil {
		return contract.Strip{}, false
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found {
		// A strip that cannot be read is treated as none; every caller has an
		// answer without one.
		return contract.Strip{}, false
	}
	if !strip.IssuedFrom(input.Station.Facility) {
		return contract.Strip{}, false
	}
	return strip, true
}

// squawkingAssignedCode reports whether the target is displaying the code the
// clearance assigned it. FAA JO 7110.65 5-3-1 b makes that a method of
// identification in its own right, whatever the distance from the field.
func squawkingAssignedCode(strip contract.Strip, ownship contract.AircraftState) bool {
	assigned := strings.TrimSpace(strip.SquawkCode)
	if assigned == "" || ownship.SquawkCode <= 0 {
		// Zero is the simulator reporting no code, and never matches an
		// assignment.
		return false
	}
	return assigned == fmt.Sprintf("%04d", ownship.SquawkCode)
}

// goingTo is the level the flight is working toward: the strip's cruise when it
// carries one, and otherwise its level, because a cruise of zero means the two
// are the same (contract.Strip). A climb-via-SID strip is such a one: its level
// is the expected cruise.
func goingTo(strip contract.Strip) int {
	if strip.CruiseAltitudeFt > 0 {
		return strip.CruiseAltitudeFt
	}
	return strip.AltitudeFt
}

// goingTo is the level the flight is working toward: the strip's, or with no
// strip on the board, the higher of what the pilot asked this position for and
// the cruise they filed.
//
// A request is not a clearance (FAA JO 7110.65 4-3-2e). It only says that the
// aircraft has further to go than this position can take it.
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

// clearedAltitude is the level the strip assigns. Zero when there is no strip,
// it carries no level, or the clearance is a climb-via or a published climb,
// whose strip carries the cruise instead of an assignment.
func clearedAltitude(strip contract.Strip, found bool) int {
	if !found || !strip.Cleared() || strip.ClimbVia || strip.PublishedClimb {
		return 0
	}
	return strip.AltitudeFt
}
