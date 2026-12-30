package center

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Back on the route after a vector.
//
// A position that takes an aircraft on a vector owns ending it (FAA JO 7110.65
// 5-6-2): when the turn back is clear of traffic, the aircraft is cleared
// direct to the next fix on its route.
//
// Clear of traffic means a straight track to that fix keeps five miles or a
// thousand feet from every other aircraft for resumeHorizon, the prediction the
// safety alert and every level assignment here use. It is also not given to the side
// of traffic there is an alert open about. It is not said while an instruction is
// waiting to be read back.

// OnVector is an aircraft on a heading this position must end.
type OnVector struct {
	// HeadingDeg is magnetic, as it was assigned or reported.
	HeadingDeg int `json:"headingDeg"`
	// Toward is the fix the vector was for, where whoever gave it said.
	Toward string `json:"toward,omitempty"`
	// From is how this position learned it: "handoff" or "pilot".
	From string `json:"from,omitempty"`
}

// resumeHorizon is how far ahead a turn back to the route is checked.
const resumeHorizon = 3 * time.Minute

// resumeRoute clears an aircraft on a vector direct to its route when the turn
// is clear. asked is the pilot asking for it, which is answered either way.
func (m *Module) resumeRoute(ctx context.Context, rec *recorder, state State, input contract.Input, asked bool) (contract.Outcome, bool, error) {
	if state.OnVector == nil || state.IdentifiedBy != input.Station.ID || state.handedOnBy(input.Station.ID) {
		return contract.Outcome{}, false, nil
	}
	if !asked && state.Assigned != nil && !state.Assigned.ReadBack {
		return contract.Outcome{}, false, nil
	}
	callsign := input.Flight.Callsign
	points, next, found := m.routeAhead(ctx, input)
	if !found || next >= len(points) {
		if !asked {
			return contract.Outcome{}, false, nil
		}
		// Nothing placed ahead to send it to: the pilot navigates.
		rec.Add(eventVectorEnded, struct{}{})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, address(callsign, line("resume_own_navigation")),
			[]contract.Element{contract.Actionless(contract.ElementResumeNavigation)})
		return outcome, true, err
	}
	point := points[next]
	if wanted := strings.ToUpper(strings.TrimSpace(state.OnVector.Toward)); wanted != "" {
		for _, ahead := range points[next:] {
			if ahead.ident == wanted {
				point = ahead
				break
			}
		}
	}
	level, clears := m.directOver(ctx, state, input, point.ident, false)
	if !clears {
		// The ground is in the way, at least from this low. The heading stands
		// until the direct is clear of it (terrain.go).
		if !asked {
			return contract.Outcome{}, false, nil
		}
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			address(callsign, line("unable_terrain_continue",
				"heading", spokenHeading(state.OnVector.HeadingDeg), "fix", spokenFix(point.ident))))
		return outcome, true, err
	}
	if m.directBlocked(ctx, state, input, point, level) {
		if !asked {
			return contract.Outcome{}, false, nil
		}
		outcome, err := rec.speak(input, contract.CategoryAdvisory,
			address(callsign, line("unable_traffic_continue",
				"heading", spokenHeading(state.OnVector.HeadingDeg), "fix", spokenFix(point.ident))))
		return outcome, true, err
	}
	outcome, err := m.sendDirect(rec, state, input, point, level)
	return outcome, true, err
}

// turnBackBlocked is the first aircraft in the way of a straight track to the fix:
// one it would lose separation with, or one there is an alert open about on the side
// it would turn to.
func (m *Module) turnBackBlocked(ctx context.Context, state State, input contract.Input, point routePoint) (encounter, bool) {
	ownship := input.World.Ownship
	from := ownship.Position()
	along := input.OnHeading(from.BearingTo(geo.At(point.latitude, point.longitude)))
	level := ownship.AltitudeFtMSL
	switch {
	case state.DescendVia && state.DescendViaFt > 0:
		level = float64(state.DescendViaFt)
	case state.Assigned != nil && state.Assigned.AltitudeFt > 0:
		level = float64(state.Assigned.AltitudeFt)
	}
	for _, other := range m.others(ctx, input) {
		if alerted(state, other.Track.ID) && turnsToward(ownship, along.World.Ownship.HeadingDeg, other.Track) {
			return encounter{Other: other}, true
		}
		if found, lost := lossWith(along.World.Ownship, level, other, resumeHorizon); lost {
			return found, true
		}
	}
	if found, lost := m.climbedThrough(ctx, along, level); lost && found.After <= resumeHorizon {
		return found, true
	}
	return encounter{}, false
}

const (
	// noTurnDeg is a turn too small to bring an aircraft nearer to anything.
	noTurnDeg = 5.0
	// eitherWayDeg is a turn a pilot may make to either side.
	eitherWayDeg = 150.0
)

// turnsToward reports a turn to the side another aircraft is on. The prediction has
// the aircraft on its new heading at once, and does not see what it turns past.
func turnsToward(ownship contract.AircraftState, headingDeg float64, other contract.Track) bool {
	from := ownship.Position()
	turn := math.Remainder(headingDeg-ownship.HeadingDeg, 360)
	if math.Abs(turn) < noTurnDeg {
		return false
	}
	side := math.Remainder(from.BearingTo(other.Position())-ownship.HeadingDeg, 360)
	return math.Abs(turn) > eitherWayDeg || turn*side > 0
}

// spokenHeading is a heading said digit by digit: "two seven zero".
func spokenHeading(degrees int) string {
	if degrees <= 0 {
		degrees = 360
	}
	digits := strconv.Itoa(degrees)
	for len(digits) < 3 {
		digits = "0" + digits
	}
	return contract.SpokenDigits(digits)
}

// reportedHeading is a heading a pilot said they are flying, as a magnetic
// heading.
func reportedHeading(said string) (int, bool) {
	heading, err := strconv.Atoi(strings.TrimSpace(said))
	if err != nil || heading < 1 || heading > 360 {
		return 0, false
	}
	return heading, true
}
