package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var runway25 = Runway{Ident: "25", Threshold: At(45.3232, -75.6484), CourseDeg: 250, ElevationFt: 374}

func advance(f *Flight, seconds int, until func(*Flight) bool) int {
	for i := range seconds {
		if until != nil && until(f) {
			return i
		}
		f.Advance(1)
	}
	return seconds
}

// A whole flight, as the pilot is told it: taxi with a hold short, line up,
// take off and climb out, fly a leg, come round onto the final and land.
func TestAFlightFromTheStandToTheRunwayAndBack(t *testing.T) {
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	f.Advance(5)
	assert.Equal(t, PhaseParked, f.Phase)
	assert.Zero(t, f.State.GroundspeedKts)

	f.Taxi([]Point{hold, runway25.Threshold}, []Point{hold})
	advance(f, 600, func(f *Flight) bool { return f.Holding() })
	require.True(t, f.Holding(), "stopped at the hold short")
	assert.Less(t, DistanceNM(f.State.Position, hold)*MetresPerNM, HoldShortStopM+10)

	f.LineUp(runway25)
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseLinedUp })
	require.Equal(t, PhaseLinedUp, f.Phase, "on the runway")

	f.TakeOff(runway25, 6000)
	advance(f, 200, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	require.Equal(t, PhaseAirborne, f.Phase, "lifted off at the rotate speed")
	assert.False(t, f.State.OnGround)
	advance(f, 600, func(f *Flight) bool { return f.State.AltitudeFt >= 6000 })
	assert.InDelta(t, 6000, f.State.AltitudeFt, 1, "levelled at the cleared altitude")
	assert.LessOrEqual(t, f.State.GroundspeedKts, SpeedLimitKts+0.001, "under the limit below ten thousand")

	fix := Destination(runway25.Threshold, 250, 15)
	f.Fly([]Leg{{Path: "TF", Fix: fix, HasFix: true}})
	advance(f, 900, func(f *Flight) bool { return DistanceNM(f.State.Position, fix) < 1 })
	require.Less(t, DistanceNM(f.State.Position, fix), 1.5, "flew the leg")

	f.Heading(70)
	f.Altitude(3000)
	advance(f, 300, nil)
	f.Approach(runway25)
	require.Equal(t, PhaseFinal, f.Phase)
	f.now.LandingCleared = true

	// Back round onto the final from the far side: out east, then the approach.
	f.State.Position = Destination(runway25.Threshold, 70, 10)
	f.State.HeadingDeg, f.State.AltitudeFt = 250, 3400
	advance(f, 900, func(f *Flight) bool { return f.Phase != PhaseFinal })
	require.Equal(t, PhaseRollout, f.Phase, "touched down")
	assert.True(t, f.State.OnGround)
	assert.Less(t, DistanceNM(f.State.Position, runway25.Threshold), 1.5, "near the threshold")
	advance(f, 120, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Equal(t, PhaseStopped, f.Phase, "slowed to leave the runway")
}

func TestAGoAroundClimbsAwayOnTheRunwayHeading(t *testing.T) {
	s := State{Position: Destination(runway25.Threshold, 70, 2), AltitudeFt: 1000, HeadingDeg: 250, GroundspeedKts: 140}
	f := Airborne(s, a320)
	f.Approach(runway25)
	f.Advance(1)
	f.GoAround()
	require.Equal(t, PhaseAirborne, f.Phase)
	advance(f, 120, nil)
	assert.Greater(t, f.State.AltitudeFt, 1500.0, "climbing")
	assert.InDelta(t, 250, f.State.HeadingDeg, 1)
}

func TestAHeadingReplacesTheLegs(t *testing.T) {
	f := Airborne(State{Position: At(45, -75), AltitudeFt: 8000, HeadingDeg: 0, GroundspeedKts: 250}, a320)
	f.Fly([]Leg{{Path: "TF", Fix: At(46, -75), HasFix: true}})
	f.Heading(90)
	advance(f, 60, nil)
	assert.InDelta(t, 90, f.State.HeadingDeg, 0.01)
}

// With nothing assigned, an aircraft filed direct flies to its destination.
func TestOwnNavigationIsTowardTheDestination(t *testing.T) {
	f := Airborne(State{Position: At(45.33, -74.26), AltitudeFt: 10000, HeadingDeg: 0, GroundspeedKts: 250}, a320)
	f.Toward(runway25.Threshold)
	advance(f, 120, nil)
	assert.InDelta(t, BearingDeg(f.State.Position, runway25.Threshold), f.State.HeadingDeg, 2)
}

// With a filed route, its own navigation flies the route point by point
// before it turns for the destination, rather than cutting the great circle.
func TestOwnNavigationFliesTheFiledRoute(t *testing.T) {
	start := At(45, -75)
	east := Destination(start, 90, 30)
	north := Destination(east, 0, 30)
	destination := Destination(north, 270, 60)
	f := Airborne(State{Position: start, AltitudeFt: 20000, HeadingDeg: 90, GroundspeedKts: 300}, a320)
	f.Toward(destination)
	f.Route([]Point{east, north})

	var reachedEast, reachedNorth bool
	for i := 0; i < 4*60*20 && !reachedNorth; i++ {
		f.Advance(0.25)
		if DistanceNM(f.State.Position, east) < RouteCaptureNM+1 {
			reachedEast = true
		}
		if DistanceNM(f.State.Position, north) < RouteCaptureNM+1 {
			reachedNorth = true
		}
	}
	assert.True(t, reachedEast, "flew by the first route point")
	assert.True(t, reachedNorth, "then the second")
	advance(f, 120, nil)
	assert.InDelta(t, BearingDeg(f.State.Position, destination), f.State.HeadingDeg, 3, "and then for the destination")
}

// An aircraft taken over past the end of its route has none of it left to fly
// and goes on to the destination, rather than back to the first point.
func TestAnAircraftPastTheEndOfItsRouteGoesOnToTheDestination(t *testing.T) {
	first := At(47, -122)
	second := Destination(first, 150, 400)
	last := Destination(second, 150, 300)
	at := Destination(last, 150, 80)
	destination := Destination(at, 150, 30)
	f := Airborne(State{Position: at, AltitudeFt: 15000, HeadingDeg: 150, GroundspeedKts: 300}, a320)
	f.Toward(destination)
	f.Route([]Point{first, second, last})
	assert.Empty(t, f.now.Route, "nothing of the route is ahead")
	advance(f, 30, nil)
	assert.InDelta(t, BearingDeg(f.State.Position, destination), f.State.HeadingDeg, 3)
}

// An aircraft already past a route point, taken over in the air or let go
// off a vector, rejoins the route ahead rather than turning back for it.
func TestOwnNavigationSkipsRoutePointsBehind(t *testing.T) {
	behind := At(45, -76)
	ahead := At(45, -74)
	destination := At(45, -73)
	f := Airborne(State{Position: At(45, -75), AltitudeFt: 20000, HeadingDeg: 90, GroundspeedKts: 300}, a320)
	f.Toward(destination)
	f.Route([]Point{behind, ahead})
	advance(f, 30, nil)
	assert.InDelta(t, BearingDeg(f.State.Position, ahead), f.State.HeadingDeg, 3)
}

// UAL1765 was taken over half a mile from a corner of its route, 40 miles from Denver, and
// turned right round for the first point of it, near the field it had left.
func TestAnAircraftTakenOverAtACornerFliesOn(t *testing.T) {
	first := At(40.7, -81.0)
	route := []Point{first, At(41.52, -91.61), At(40.38, -102.9), At(40.1795, -103.905), At(39.97, -104.35), At(39.89, -104.5)}
	f := Airborne(State{Position: At(40.1818, -103.8990), AltitudeFt: 16239, HeadingDeg: 252, GroundspeedKts: 290}, a320)
	f.Route(route)
	next, found := f.ownNavigation()
	require.True(t, found)
	assert.Equal(t, route[4], next)
	advance(f, 60, nil)
	assert.InDelta(t, BearingDeg(f.State.Position, route[4]), f.State.HeadingDeg, 5)
}

// Wherever along its route an aircraft is taken over, nothing behind it is ahead.
func TestARouteIsJoinedAheadAtEveryPointOfIt(t *testing.T) {
	route := []Point{At(45, -75)}
	for i, course := range []float64{90, 60, 130, 100, 20, 75} {
		route = append(route, Destination(route[i], course, 25))
	}
	for i := 1; i < len(route)-1; i++ {
		in, out := BearingDeg(route[i-1], route[i]), BearingDeg(route[i], route[i+1])
		for name, c := range map[string]struct {
			at   Point
			next int
		}{
			"three miles before": {Destination(route[i], in+180, 3), i},
			"just before":        {Destination(route[i], in+180, 0.5), i + 1},
			"on it":              {route[i], i + 1},
			"just after":         {Destination(route[i], out, 0.5), i + 1},
			"three miles after":  {Destination(route[i], out, 3), i + 1},
			"flown past it":      {Destination(route[i], in, 3), i + 1},
		} {
			f := Airborne(State{Position: c.at, AltitudeFt: 30000, HeadingDeg: in, GroundspeedKts: 440}, a320)
			f.Route(route)
			next, found := f.ownNavigation()
			require.True(t, found)
			assert.Equal(t, route[c.next], next, "point %d, %s", i, name)
		}
	}
}

// A departure that comes back by its field is flown from its first point, though a later
// one is nearer the stand.
func TestAParkedAircraftFliesItsRouteFromTheStart(t *testing.T) {
	stand := At(45, -75)
	route := []Point{Destination(stand, 270, 12), Destination(stand, 290, 5), Destination(stand, 290, 40)}
	f := Parked(stand, 0, 374, a320)
	f.Route(route)
	assert.Equal(t, route, f.now.Route)
}

// A filed route carries its SID's fixes. An aircraft sent along the SID, or
// direct to a fix on the route, picks the route up after the last of them
// rather than turning back for the SID's first fix when the procedure ends.
func TestAProcedureOnTheRouteIsWhereTheRouteIsRejoined(t *testing.T) {
	start := At(45, -75)
	first, transition, next := Destination(start, 90, 10), Destination(start, 90, 30), Destination(start, 90, 90)
	f := Airborne(State{Position: start, AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}, a320)
	f.Route([]Point{first, transition, next})
	f.Fly([]Leg{{Path: "TF", Fix: first, HasFix: true}, {Path: "TF", Fix: transition, HasFix: true}})
	assert.Equal(t, []Point{next}, f.now.Route, "the SID's fixes are the procedure's now")
	assert.Equal(t, transition, f.now.RouteFrom)

	g := Airborne(State{Position: start, AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}, a320)
	g.Route([]Point{first, transition, next})
	g.Direct(transition)
	assert.Equal(t, []Point{next}, g.now.Route, "direct to a route fix rejoins after it")

	h := Airborne(State{Position: start, AltitudeFt: 5000, HeadingDeg: 90, GroundspeedKts: 250}, a320)
	h.Route([]Point{first, transition, next})
	h.Direct(Destination(start, 0, 40))
	assert.Equal(t, []Point{first, transition, next}, h.now.Route, "a fix off the route leaves it as it was")
}

// The route still ahead survives a snapshot.
func TestTheRouteIsKeptInASnapshot(t *testing.T) {
	f := Airborne(State{Position: At(45, -75), AltitudeFt: 20000, HeadingDeg: 90, GroundspeedKts: 300}, a320)
	f.Route([]Point{At(45, -74), At(46, -74)})
	restored, err := Restore(f.Snapshot(), nil)
	require.NoError(t, err)
	assert.Equal(t, f.now.Route, restored.now.Route)
	assert.Equal(t, f.now.RouteFrom, restored.now.RouteFrom)
}

// A flight as a cockpit draws it, sampled at the fleet's step: nothing changes
// in one sample that takes an aircraft seconds to change.
func TestAFlightIsFlownWithoutSteps(t *testing.T) {
	const dt = 0.25
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	f.Taxi([]Point{hold, runway25.Threshold}, []Point{hold})
	for i := 0; i < 4000 && !f.Holding(); i++ {
		f.Advance(dt)
	}
	f.LineUp(runway25)
	for i := 0; i < 4000 && f.Phase != PhaseLinedUp; i++ {
		f.Advance(dt)
	}
	f.TakeOff(runway25, 6000)

	var touchdownFPM float64
	fly := func(seconds float64, until func() bool) {
		t.Helper()
		for i := 0; i < int(seconds/dt) && (until == nil || !until()); i++ {
			prev := f.State
			f.Advance(dt)
			s := f.State
			if s.OnGround && !prev.OnGround {
				touchdownFPM = -prev.VerticalSpeedFPM
			}
			if prev.OnGround || s.OnGround {
				continue
			}
			require.LessOrEqual(t, math.Abs(s.VerticalSpeedFPM-prev.VerticalSpeedFPM), 200.0,
				"vertical speed %.0f to %.0f fpm in one step, %s at %.0f ft", prev.VerticalSpeedFPM, s.VerticalSpeedFPM, f.Phase, s.AltitudeFt)
			require.LessOrEqual(t, math.Abs(s.TurnRateDegPerSec-prev.TurnRateDegPerSec), 0.6,
				"turn rate %.2f to %.2f deg/s in one step, %s", prev.TurnRateDegPerSec, s.TurnRateDegPerSec, f.Phase)
			require.InDelta(t, prev.AltitudeFt+s.VerticalSpeedFPM*dt/60, s.AltitudeFt, 0.5,
				"altitude jumped, %s at %.0f ft", f.Phase, s.AltitudeFt)
		}
	}

	fly(200, func() bool { return f.Phase == PhaseAirborne })
	require.Equal(t, PhaseAirborne, f.Phase)
	fly(5, nil)
	assert.Less(t, f.State.VerticalSpeedFPM, a320.ClimbFPM, "five seconds after lift-off the climb is still building")
	assert.Greater(t, f.State.VerticalSpeedFPM, 1000.0)
	fly(600, func() bool { return f.State.AltitudeFt == 6000 && f.State.VerticalSpeedFPM == 0 })
	assert.Equal(t, 6000.0, f.State.AltitudeFt, "levelled at the cleared altitude")

	fix := Destination(runway25.Threshold, 250, 15)
	f.Fly([]Leg{{Path: "TF", Fix: fix, HasFix: true}})
	fly(900, func() bool { return DistanceNM(f.State.Position, fix) < 1 })
	f.Heading(70)
	f.Altitude(3000)
	fly(300, nil)
	f.Approach(runway25)
	f.now.LandingCleared = true
	fly(1800, func() bool { return f.Phase != PhaseFinal })
	require.Equal(t, PhaseRollout, f.Phase, "landed")
	assert.Greater(t, touchdownFPM, 50.0, "a touchdown, not a float")
	assert.Less(t, touchdownFPM, 300.0, "flared: the glide path's 740 fpm taken off before the wheels meet the runway")
}
