package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func flyFor(f *Flight, seconds int) {
	for range seconds * 2 {
		f.Advance(0.5)
	}
}

// "Proceed direct MUSIT, resume own navigation": at MUSIT the aircraft flies
// on along its filed route, not on the heading it arrived on. Out of Toronto
// three departures held 310 for four hours after their last fix.
func TestAtTheLastFixOfADirectTheRouteResumes(t *testing.T) {
	start := At(43.80, -79.80)
	musit := Destination(start, 320, 8)
	next := Destination(musit, 250, 60)
	f := Airborne(State{Position: start, AltitudeFt: 12000, HeadingDeg: 320, GroundspeedKts: 280},
		Performance{ClimbKts: 250, CruiseKts: 420, ClimbFPM: 2000, DescentFPM: 1800})
	f.Route([]Point{musit, next})
	f.Direct(musit)
	flyFor(f, 240)
	assert.False(t, f.now.HasHeading, "on its own navigation, not a heading")
	assert.InDelta(t, BearingDeg(f.State.Position, next), f.airborneTargets().TrackDeg, 1, "toward the next point on its route")
	flyFor(f, 120)
	assert.InDelta(t, BearingDeg(f.State.Position, next), f.State.HeadingDeg, 15, "and flying it")
}

// A procedure that ends climbing on a course ends in vectors, and keeps the
// heading until it is given one.
func TestAProcedureEndingOnACourseHoldsIt(t *testing.T) {
	start := At(43.80, -79.80)
	f := Airborne(State{Position: start, AltitudeFt: 3000, HeadingDeg: 240, GroundspeedKts: 200},
		Performance{ClimbKts: 250, CruiseKts: 420, ClimbFPM: 2000, DescentFPM: 1800})
	f.Toward(Destination(start, 60, 300))
	f.Fly([]Leg{{Path: "VA", CourseDeg: 240, AltitudeFt: 4000}})
	f.Altitude(10000)
	flyFor(f, 120)
	assert.True(t, f.now.HasHeading, "vectors expected")
	assert.InDelta(t, 240, f.State.HeadingDeg, 5)
}
