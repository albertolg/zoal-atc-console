package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Diverging departures.
//
// The distance between two departures at takeoff does not hold behind a slower
// aircraft on the same course. FAA JO 7110.65 5-8-3 therefore separates
// successive departures by course: one mile when the courses diverge by fifteen
// degrees or more immediately after takeoff, rather than three on a common
// course (5-5-4). The diverging course is an initial heading assigned with the
// takeoff clearance (5-8-2). NAV CANADA's radar departure rule needs the same
// result: identified within a mile of the runway end with radar separation from
// that point (ATC MANOPS 541.2).
//
// A heading is given only to an aircraft with no procedure to fly. Turning an
// aircraft off a published departure would amend a clearance this position did
// not issue, so that aircraft waits for the interval instead.
//
// The heading comes from the departure procedures published for the same
// runway. A tower's own initial headings are in a letter of agreement no
// published file carries, but the procedures' opening headings and courses show
// the directions departures fan out in. The one chosen diverges from the leader
// and lies nearest the way the aircraft is going, said as published. Only a
// runway with no departure procedure falls back to a heading twenty degrees or
// more toward the first fix on the cleared route.
//
// Every heading said is magnetic. The runway and the traffic are measured in
// true degrees, so a field whose magnetic variation is not known gets no
// heading.

const (
	// divergingTurnDeg is how far off the runway heading the fallback heading
	// is turned: the fifteen degrees 5-8-3 asks for, and a margin for a leader
	// that is already a few degrees off the centreline.
	divergingTurnDeg = 20
	// divergingLookNM is how far ahead a departure on the same course is still
	// one this aircraft could close on before Departure has it.
	divergingLookNM = wakeLookNM
	// fanSpreadDeg bounds the published fan to the turns made immediately
	// after departure: a procedure that turns back over the field is not a
	// direction to send an aircraft off the runway end.
	fanSpreadDeg = 90
	// runwayHeadingDeg is how close a published course is to the runway's own
	// to be the runway heading rather than a turn.
	runwayHeadingDeg = 5
)

// initialHeading is a heading assigned with a takeoff clearance, and which way
// the aircraft turns onto it.
type initialHeading struct {
	// HeadingDeg is magnetic, as said and as flown.
	HeadingDeg int  `json:"headingDeg,omitempty"`
	Right      bool `json:"right,omitempty"`
	// TrueDeg is the same course in true degrees, which is what traffic is
	// measured in.
	TrueDeg float64 `json:"trueDeg,omitempty"`
}

// turn is the way the aircraft turns onto it, as said and as sent.
func (h *initialHeading) turn() contract.TurnDirection {
	if h.Right {
		return contract.TurnRight
	}
	return contract.TurnLeft
}

// divergingHeading is the heading this departure is given with its takeoff
// clearance, where a departure ahead of it is on a common course and it has
// no procedure to fly. False where it flies the runway heading or its
// procedure.
func (m *Module) divergingHeading(ctx context.Context, input contract.Input, on pavement) (initialHeading, bool) {
	threshold, far, found := ends(on)
	if !found {
		return initialHeading{}, false
	}
	runway, found := runwayHeading(threshold, far)
	if !found {
		return initialHeading{}, false
	}
	leader, ahead := commonCourseAhead(input, threshold, runway)
	if !ahead {
		return initialHeading{}, false
	}
	strip, onTheBoard := m.strip(ctx, input)
	if onTheBoard && strings.TrimSpace(strip.DepartureProcedure) != "" {
		return initialHeading{}, false
	}
	airport, known := m.airport(ctx, input)
	if !known || !airport.MagneticVariationKnown {
		return initialHeading{}, false
	}
	route, routed := m.routeBearing(ctx, strip, onTheBoard, threshold)
	if fan := m.publishedFan(ctx, airport, on, threshold, runway); len(fan) > 0 {
		return chooseFromFan(fan, leader.GroundTrackDeg, runway, route, routed)
	}
	if !routed {
		return initialHeading{}, false
	}
	side := math.Mod(route-runway+540, 360) - 180
	if math.Abs(side) < departureDivergingDeg/3 {
		// Nearly straight ahead: neither side is right, and the interval
		// decides.
		return initialHeading{}, false
	}
	turn := math.Copysign(1, side)
	for offset := float64(divergingTurnDeg); offset <= departureAlignedDeg; offset += 5 {
		course := math.Mod(runway+turn*offset+360, 360)
		heading := initialHeading{
			HeadingDeg: assignableHeading(course - airport.MagneticVariationDeg),
			Right:      turn > 0,
		}
		heading.TrueDeg = math.Mod(float64(heading.HeadingDeg)+airport.MagneticVariationDeg+360, 360)
		if angleBetween(heading.TrueDeg, leader.GroundTrackDeg) >= departureDivergingDeg {
			return heading, true
		}
	}
	return initialHeading{}, false
}

// chooseFromFan is the published heading that diverges from the leader by the
// minimum and lies nearest the route, or the smallest turn where the route is
// not known.
func chooseFromFan(fan []initialHeading, leaderDeg, runway, route float64, routed bool) (initialHeading, bool) {
	var best initialHeading
	bestCost, found := math.Inf(1), false
	for _, candidate := range fan {
		if angleBetween(candidate.TrueDeg, leaderDeg) < departureDivergingDeg {
			continue
		}
		cost := angleBetween(candidate.TrueDeg, runway)
		if routed {
			cost = angleBetween(candidate.TrueDeg, route)
		}
		if cost < bestCost {
			best, bestCost, found = candidate, cost, true
		}
	}
	return best, found
}

// publishedFan is the opening direction of every departure procedure published
// for this runway: the first published heading or course that is not the
// runway's own, or the course to the first fix where the procedure turns
// straight to one.
func (m *Module) publishedFan(ctx context.Context, airport contract.Airport, on pavement, threshold contract.RunwayEnd, runway float64) []initialHeading {
	var fan []initialHeading
	seen := map[int]bool{}
	for _, procedure := range airport.Departures(on.spoken) {
		heading, found := m.opening(ctx, procedure.Path(on.spoken, ""), airport, threshold, runway)
		if !found || seen[heading.HeadingDeg] || angleBetween(heading.TrueDeg, runway) > fanSpreadDeg {
			continue
		}
		seen[heading.HeadingDeg] = true
		fan = append(fan, heading)
	}
	return fan
}

// opening is the first direction a procedure's legs turn the aircraft onto.
func (m *Module) opening(ctx context.Context, legs []contract.ProcedureLeg, airport contract.Airport, threshold contract.RunwayEnd, runway float64) (initialHeading, bool) {
	turnedFrom := func(trueDeg float64) bool {
		return angleBetween(trueDeg, runway) >= runwayHeadingDeg
	}
	for _, leg := range legs {
		if leg.CourseDeg > 0 && headingOrCourseLeg(leg.Path) {
			trueDeg := math.Mod(float64(leg.CourseDeg)+airport.MagneticVariationDeg+360, 360)
			if !turnedFrom(trueDeg) {
				continue
			}
			return withSide(initialHeading{HeadingDeg: leg.CourseDeg, TrueDeg: trueDeg}, runway), true
		}
		if leg.Fix == "" || m.fixes == nil {
			continue
		}
		fix, found, err := m.fixes.Fix(ctx, leg.Fix, threshold.LatitudeDeg, threshold.LongitudeDeg)
		if err != nil || !found {
			return initialHeading{}, false
		}
		thresholdPosition := threshold.Position()
		trueDeg := thresholdPosition.BearingTo(fix.Position())
		if !turnedFrom(trueDeg) {
			return initialHeading{}, false
		}
		heading := initialHeading{HeadingDeg: assignableHeading(trueDeg - airport.MagneticVariationDeg)}
		heading.TrueDeg = math.Mod(float64(heading.HeadingDeg)+airport.MagneticVariationDeg+360, 360)
		return withSide(heading, runway), true
	}
	return initialHeading{}, false
}

// headingOrCourseLeg is an ARINC 424 leg flown on a published heading (V*) or
// course (C*, FA, FM) rather than to a fix.
func headingOrCourseLeg(path string) bool {
	switch path {
	case "VA", "VD", "VI", "VM", "VR", "CA", "CD", "CI", "CR", "FA", "FM":
		return true
	}
	return false
}

func withSide(heading initialHeading, runway float64) initialHeading {
	heading.Right = math.Mod(heading.TrueDeg-runway+540, 360)-180 > 0
	return heading
}

// assignableHeading is a magnetic course as a heading a controller assigns: the
// nearest five degrees, 360 rather than 000.
func assignableHeading(magnetic float64) int {
	heading := int(math.Round(math.Mod(magnetic+360, 360)/5)) * 5
	if heading <= 0 {
		heading += 360
	}
	if heading > 360 {
		heading -= 360
	}
	return heading
}

// commonCourseAhead is the nearest airborne departure ahead on this runway's
// path whose course is within the diverging minimum of the runway's.
func commonCourseAhead(input contract.Input, threshold contract.RunwayEnd, runway float64) (contract.Track, bool) {
	unitEast := math.Sin(runway * math.Pi / 180)
	unitNorth := math.Cos(runway * math.Pi / 180)
	var best contract.Track
	bestNM, found := math.Inf(1), false
	for _, track := range input.World.Tracks {
		if track.OnGround || track.AltitudeFtMSL-input.World.Ownship.AltitudeFtMSL >= departureCeilingFt {
			continue
		}
		if angleBetween(track.GroundTrackDeg, runway) >= departureDivergingDeg {
			continue
		}
		thresholdPosition := threshold.Position()
		x, y := thresholdPosition.OffsetMeters(track.Position())
		along := (x*unitEast + y*unitNorth) / metersPerNauticalMile
		across := math.Abs(x*unitNorth-y*unitEast) / metersPerNauticalMile
		if along <= 0 || along > divergingLookNM || across > wakeLateralNM {
			continue
		}
		if along < bestNM {
			best, bestNM, found = track, along, true
		}
	}
	return best, found
}

// routeBearing is the true course from the runway to the first fix on the
// cleared route, where there is one this console can place.
func (m *Module) routeBearing(ctx context.Context, strip contract.Strip, onTheBoard bool, threshold contract.RunwayEnd) (float64, bool) {
	if !onTheBoard || m.fixes == nil {
		return 0, false
	}
	ident := contract.FirstRouteFix(strip.Route)
	if ident == "" {
		return 0, false
	}
	fix, found, err := m.fixes.Fix(ctx, ident, threshold.LatitudeDeg, threshold.LongitudeDeg)
	if err != nil || !found {
		return 0, false
	}
	thresholdPosition := threshold.Position()
	return thresholdPosition.BearingTo(fix.Position()), true
}

// airport is the field this position works, as published.
func (m *Module) airport(ctx context.Context, input contract.Input) (contract.Airport, bool) {
	if m.airports == nil {
		return contract.Airport{}, false
	}
	airport, found, err := m.airports.Airport(ctx, input.Station.Facility)
	if err != nil || !found {
		return contract.Airport{}, false
	}
	return airport, true
}

// strip is this aircraft's clearance as the position that issued it wrote it,
// when this field issued it.
func (m *Module) strip(ctx context.Context, input contract.Input) (contract.Strip, bool) {
	if m.strips == nil {
		return contract.Strip{}, false
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found || !strip.IssuedFrom(input.Station.Facility) {
		return contract.Strip{}, false
	}
	return strip, true
}
