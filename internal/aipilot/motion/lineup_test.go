package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var runway25Far = Destination(runway25.Threshold, runway25.CourseDeg, 1)

// metresAlong and metresOff are where a point is against runway 25's
// centreline: along it from the threshold, and off it to the right.
func metresAlong(p Point) float64 {
	return AlongTrackNM(runway25.Threshold, runway25Far, p) * MetresPerNM
}
func metresOff(p Point) float64 {
	return CrossTrackNM(runway25.Threshold, runway25Far, p) * MetresPerNM
}

// An aircraft holding short at an intersection 1,200 m down the runway lines
// up there, not at the threshold behind it.
func TestALineUpAtAnIntersectionEntersWhereItHolds(t *testing.T) {
	abeam := Destination(runway25.Threshold, runway25.CourseDeg, 1200/MetresPerNM)
	hold := Destination(abeam, runway25.CourseDeg+90, 80/MetresPerNM)
	f := Parked(Destination(hold, runway25.CourseDeg+90, 200/MetresPerNM), runway25.CourseDeg-90, 374, a320)
	f.Taxi([]Point{hold}, []Point{hold})
	// A route that ends at the hold line finishes there, stopped.
	advance(f, 300, func(f *Flight) bool { return f.Phase == PhaseStopped && f.State.GroundspeedKts == 0 })
	require.Equal(t, PhaseStopped, f.Phase)
	assert.Less(t, DistanceNM(f.State.Position, hold)*MetresPerNM, HoldShortStopM+10)

	f.LineUp(runway25)
	nearest := math.Inf(1)
	for i := 0; i < 4*300 && f.Phase != PhaseLinedUp; i++ {
		f.Advance(0.25)
		nearest = min(nearest, metresAlong(f.State.Position))
	}
	require.Equal(t, PhaseLinedUp, f.Phase)
	assert.Greater(t, nearest, 1150.0, "never back toward the threshold")
	assert.InDelta(t, 1200+LineUpRollM, metresAlong(f.State.Position), 25, "lined up just past the intersection")
	assert.InDelta(t, 0, metresOff(f.State.Position), 3, "on the centreline")
	assert.InDelta(t, 0, AngleDiff(runway25.CourseDeg, f.State.HeadingDeg), 3, "facing along it")
}

// A line-up given while the aircraft is still taxiing finishes the route,
// stops at a crossing on it, and enters abeam the route's end.
func TestALineUpBeforeTheRunwayFinishesTheTaxi(t *testing.T) {
	abeam := Destination(runway25.Threshold, runway25.CourseDeg, 600/MetresPerNM)
	hold := Destination(abeam, runway25.CourseDeg+90, 80/MetresPerNM)
	corner := Destination(hold, runway25.CourseDeg+90, 300/MetresPerNM)
	crossing := Destination(corner, runway25.CourseDeg+180, 200/MetresPerNM)
	start := Destination(crossing, runway25.CourseDeg+180, 200/MetresPerNM)
	f := Parked(start, runway25.CourseDeg, 374, a320)
	f.Taxi([]Point{crossing, corner, hold}, []Point{crossing, hold})
	f.Advance(1)

	f.LineUp(runway25)
	advance(f, 300, func(f *Flight) bool { return f.Holding() })
	require.True(t, f.Holding(), "still stops at the crossing")
	assert.Less(t, DistanceNM(f.State.Position, crossing)*MetresPerNM, HoldShortStopM+10)
	f.Release()

	advance(f, 600, func(f *Flight) bool { return f.Phase == PhaseLinedUp })
	require.Equal(t, PhaseLinedUp, f.Phase, "not stopped at the runway's own hold")
	assert.InDelta(t, 600+LineUpRollM, metresAlong(f.State.Position), 25)
	assert.InDelta(t, 0, metresOff(f.State.Position), 3)
}

// The take-off roll steers onto the centreline rather than setting the
// heading: begun 5° off and 4 m right of it, the heading does not jump, and
// the aircraft lifts off on the centreline.
func TestATakeOffRollSteersOntoTheCentreline(t *testing.T) {
	start := Destination(Destination(runway25.Threshold, runway25.CourseDeg, 100/MetresPerNM), runway25.CourseDeg+90, 4/MetresPerNM)
	f := Parked(start, runway25.CourseDeg+5, 374, a320)
	f.Phase = PhaseLinedUp
	f.TakeOff(runway25, 6000)
	require.Equal(t, PhaseTakeoff, f.Phase)
	f.Advance(0.25)
	assert.InDelta(t, runway25.CourseDeg+5, f.State.HeadingDeg, 0.5, "no jump")
	for i := 0; i < 4*120 && f.Phase == PhaseTakeoff; i++ {
		f.Advance(0.25)
	}
	require.Equal(t, PhaseAirborne, f.Phase)
	assert.InDelta(t, 0, metresOff(f.State.Position), 1.5, "lifted off on the centreline")
	assert.InDelta(t, 0, AngleDiff(runway25.CourseDeg, f.State.HeadingDeg), 1)
}
