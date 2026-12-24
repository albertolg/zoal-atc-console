package center

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// nearPointNM is how close a route point can be before its bearing says more
// about where the aircraft is than where it is going.
const nearPointNM = 3.0

// reportedLevelToleranceFt is how far a level a pilot names may be from the
// one their transponder reports before it is not a report of where they are.
// A thousand feet: a level report is the level, and an aircraft climbing
// through one says "climbing", not the level it is passing.
const reportedLevelToleranceFt = 1000.0

// courseOfFlight is the direction the aircraft is flying its clearance, which
// is what the direction-of-flight rule is written on (FAA JO 7110.65 4-5-2;
// CAR 602.34 in Canada), and not the way its nose happens to point.
//
// Out of Montreal on 25 October AC21 was cleared direct FAWNS, southwest of
// it, and asked for flight level three eight zero three seconds later, still
// on the runway heading of 048. Center took the heading for the direction of
// flight, called the aircraft eastbound, and refused the even level the
// clearance had told the pilot to expect.
//
// So it is the bearing to the next point on the cleared route the aircraft has
// not yet passed and is more than a few miles from — a direct is to a point on
// that route — and the heading only where there is no route to read.
func (m *Module) courseOfFlight(ctx context.Context, input contract.Input) flightCourse {
	ownship := input.World.Ownship
	return m.magneticCourse(ctx, ownship, m.trueCourseOfFlight(ctx, input))
}

// flightCourse is a course of flight, and whether it is magnetic: it is true
// where nothing installed says what the variation is.
type flightCourse struct {
	deg      float64
	magnetic bool
}

// magneticCourse is a true course made magnetic with the variation where the
// aircraft is (east variation is subtracted).
func (m *Module) magneticCourse(ctx context.Context, ownship contract.AircraftState, trueDeg float64) flightCourse {
	if m.magnetic == nil {
		return flightCourse{deg: trueDeg}
	}
	variation, found, err := m.magnetic.Variation(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg)
	if err != nil || !found {
		return flightCourse{deg: trueDeg}
	}
	return flightCourse{deg: math.Mod(trueDeg-variation+720, 360), magnetic: true}
}

// trueCourseOfFlight is courseOfFlight before it is made magnetic.
func (m *Module) trueCourseOfFlight(ctx context.Context, input contract.Input) float64 {
	ownship := input.World.Ownship
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return ownship.HeadingDeg
	}
	for i := next; i < len(points); i++ {
		ownshipPosition := ownship.Position()
		east, north := ownshipPosition.OffsetMeters(geo.At(points[i].latitude, points[i].longitude))
		if math.Hypot(east, north)/metersPerNauticalMile < nearPointNM {
			continue
		}
		bearing := math.Atan2(east, north) * 180 / math.Pi
		if bearing < 0 {
			bearing += 360
		}
		return bearing
	}
	return ownship.HeadingDeg
}
