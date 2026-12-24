package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// metres is a point d metres along brg from p.
func metres(p Point, brg, d float64) Point { return Destination(p, brg, d/MetresPerNM) }

func taxiSteps(t *testing.T, taxi *Taxi, s State, seconds int) (State, Steer) {
	t.Helper()
	var steer Steer
	for range seconds {
		steer = taxi.Steer(s)
		if steer.Done || steer.Stop {
			s = Step(s, Steering(Targets{}, steer), a320, 1)
			continue
		}
		s = Step(s, Steering(Targets{}, steer), a320, 1)
	}
	return s, steer
}

func TestATaxiFollowsTheRouteToItsEnd(t *testing.T) {
	start := At(45.32, -75.66)
	a := metres(start, 90, 300)
	b := metres(a, 0, 300)
	taxi := NewTaxi([]Point{start, a, b}, nil)
	s := State{Position: start, HeadingDeg: 90, OnGround: true}
	first := taxi.Steer(s)
	assert.InDelta(t, BearingDeg(start, a), first.TrackDeg, 0.5, "the start is passed at once")
	assert.Equal(t, TaxiKts, first.SpeedKts)
	end, steer := taxiSteps(t, taxi, s, 400)
	require.True(t, steer.Done, "reached the end")
	assert.True(t, steer.Stop)
	assert.Less(t, DistanceNM(end.Position, b)*MetresPerNM, 40.0)
}

func TestATaxiSlowsForATurn(t *testing.T) {
	start := At(45.32, -75.66)
	corner := metres(start, 90, 200)
	moving := func(at float64) State {
		return State{Position: metres(corner, 270, at), HeadingDeg: 90, GroundspeedKts: TaxiKts, OnGround: true}
	}
	right := func() *Taxi {
		taxi := NewTaxi([]Point{corner, metres(corner, 0, 300)}, nil)
		taxi.Steer(State{Position: start, HeadingDeg: 90, OnGround: true})
		return taxi
	}
	assert.Equal(t, TaxiKts, right().Steer(moving(100)).SpeedKts, "a right angle a hundred metres ahead")
	assert.Equal(t, TaxiTurnKts, right().Steer(moving(30)).SpeedKts, "a right angle thirty metres ahead")

	straight := NewTaxi([]Point{corner, metres(corner, 95, 300)}, nil)
	straight.Steer(State{Position: start, HeadingDeg: 90, OnGround: true})
	assert.Equal(t, TaxiKts, straight.Steer(moving(30)).SpeedKts)

	assert.Equal(t, TaxiKts, CornerKts(-25))
	assert.Equal(t, TaxiBendKts, CornerKts(45))
	assert.Equal(t, TaxiTurnKts, CornerKts(-90))
	assert.Equal(t, TaxiSharpTurnKts, CornerKts(150))
}

// A corner is taken on the pavement: the aircraft comes off one taxiway onto
// the next's centreline without swinging wide of it, and does not speed up
// until it is lined up. Aiming at the corner point with a fixed capture swung
// a 120° corner 27 m and a 150° one 45 m outside the new taxiway, which is
// 23 m wide.
func TestATaxiTakesACornerOnThePavement(t *testing.T) {
	for _, turn := range []float64{45, 90, 120, 150, -90, -150} {
		start := At(45.32, -75.66)
		corner := metres(start, 0, 200)
		after := Destination(corner, turn, 300/MetresPerNM)
		f := Parked(start, 0, 0, a320)
		f.Taxi([]Point{corner, after}, nil)
		wide, fastest := 0.0, 0.0
		for i := 0; i < 4*150 && f.Phase == PhaseTaxiing; i++ {
			f.Advance(0.25)
			if f.taxi.now.Next < 1 {
				continue
			}
			// Outside the turn is left of the new taxiway for a right
			// turn, right of it for a left one.
			off := CrossTrackNM(corner, after, f.State.Position) * MetresPerNM
			if turn > 0 {
				off = -off
			}
			if AlongTrackNM(corner, after, f.State.Position) > 0 {
				wide = max(wide, off)
			}
			if math.Abs(AngleDiff(f.State.HeadingDeg, BearingDeg(corner, after))) > AlignedDeg+5 {
				fastest = max(fastest, f.State.GroundspeedKts)
			}
		}
		assert.LessOrEqual(t, wide, 3.0, "a %+.0f° corner swings no more than 3 m wide", turn)
		assert.LessOrEqual(t, fastest, CornerKts(turn)+0.01, "a %+.0f° corner at its own speed until lined up", turn)
		assert.Equal(t, PhaseStopped, f.Phase, "a %+.0f° corner: on to the end", turn)
	}
}

func TestAGroundTurnIsBoundByItsRadius(t *testing.T) {
	assert.Equal(t, 0.0, GroundTurnRateDegPerSec(0), "standing still the nose does not come round")
	assert.Equal(t, GroundTurnDegPerSec, GroundTurnRateDegPerSec(TaxiKts))
	assert.InDelta(t, MinTurnRadiusM, GroundTurnRadiusM(TaxiSharpTurnKts), 1e-9)
	assert.InDelta(t, TaxiKts*mpsPerKt/rad(GroundTurnDegPerSec), GroundTurnRadiusM(TaxiKts), 1e-9)
}

func TestATaxiStopsAtAHoldShortUntilReleased(t *testing.T) {
	start := At(45.32, -75.66)
	hold := metres(start, 90, 200)
	end := metres(start, 90, 400)
	taxi := NewTaxi([]Point{end}, []Point{hold})
	s := State{Position: start, HeadingDeg: 90, OnGround: true}
	s, steer := taxiSteps(t, taxi, s, 120)
	require.True(t, steer.Stop)
	assert.False(t, steer.Done)
	assert.True(t, taxi.Holding())
	assert.Less(t, DistanceNM(s.Position, hold)*MetresPerNM, HoldShortStopM+10)
	assert.Less(t, s.GroundspeedKts, 1.0, "stopped")

	taxi.Release()
	assert.False(t, taxi.Holding())
	_, steer = taxiSteps(t, taxi, s, 200)
	assert.True(t, steer.Done, "on past the line to the end")
	taxi.Release() // past the last hold: nothing
}

func TestAnEmptyTaxiIsDone(t *testing.T) {
	steer := NewTaxi(nil, nil).Steer(State{HeadingDeg: 45, OnGround: true})
	assert.True(t, steer.Done)
	assert.True(t, steer.Stop)
	assert.InDelta(t, 45, steer.TrackDeg, 1e-9)
}

// The live finding: CFLDD at the hold short of 07, at the end of its route,
// was given the whole route again from the stand ("continue taxi to runway
// zero seven") and drove straight back across the grass to its first point.
// A route the aircraft is already on is joined where it is.
func TestATaxiRouteIsJoinedWhereTheAircraftIs(t *testing.T) {
	start := At(45.32, -75.66)
	route := []Point{start, Destination(start, 90, 0.2), Destination(Destination(start, 90, 0.2), 180, 0.2)}
	end := route[2]

	atEnd := Parked(end, 180, 374, a320)
	atEnd.Taxi(route, []Point{route[1], end})
	advance(atEnd, 60, nil)
	assert.Less(t, DistanceNM(atEnd.State.Position, end)*MetresPerNM, 30.0, "stayed at the end of the route")

	midway := Parked(Destination(route[1], 180, 0.05), 180, 374, a320)
	midway.Taxi(route, []Point{route[1], end})
	advance(midway, 400, func(f *Flight) bool { return f.Holding() || f.Phase == PhaseStopped })
	assert.True(t, midway.Holding(), "held at the hold short ahead, not the one behind")
	assert.Less(t, DistanceNM(midway.State.Position, end)*MetresPerNM, HoldShortStopM+1)

	ahead := Parked(Destination(start, 270, 0.03), 90, 374, a320)
	ahead.Taxi(route, nil)
	advance(ahead, 400, func(f *Flight) bool { return f.Phase == PhaseStopped })
	assert.Less(t, DistanceNM(ahead.State.Position, end)*MetresPerNM, 30.0, "a route ahead is taxied from its start")
}
