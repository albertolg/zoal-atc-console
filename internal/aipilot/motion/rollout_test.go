package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The classes' rollouts, as PerformanceOf gives them.
var (
	narrowbody = a320
	turboprop  = Performance{RotateKts: 110, ClimbKts: 210, CruiseKts: 280, ApproachKts: 120, ClimbFPM: 1500, DescentFPM: 1500,
		LandingDecelKtsPerSec: 3.5, ExitKts: 25}
	widebody = Performance{RotateKts: 160, ClimbKts: 250, CruiseKts: 480, ApproachKts: 150, ClimbFPM: 1800, DescentFPM: 2000,
		LandingDecelKtsPerSec: 2.8, ExitKts: 30}
	regional = Performance{RotateKts: 140, ClimbKts: 250, CruiseKts: 420, ApproachKts: 132, ClimbFPM: 2200, DescentFPM: 1800,
		LandingDecelKtsPerSec: 3.2, ExitKts: 30}
	piston = Performance{RotateKts: 55, ClimbKts: 80, CruiseKts: 120, ApproachKts: 70, ClimbFPM: 700, DescentFPM: 500,
		LandingDecelKtsPerSec: 4.0, ExitKts: 12}
)

// runwayExit is an exit off cyyz05 alongM from the threshold, leaving it at
// turnDeg to the right.
type runwayExit struct{ alongM, turnDeg float64 }

// exitsOff is a Places.Exit over exits on cyyz05: the first at least
// thirty metres ahead of where it is asked, as navdata's is.
func exitsOff(exits ...runwayExit) func(Point, float64) []Point {
	return func(at Point, headingDeg float64) []Point {
		nose := Destination(at, headingDeg, 1)
		for _, e := range exits {
			node := Destination(cyyz05.Threshold, cyyz05.CourseDeg, e.alongM/MetresPerNM)
			if AlongTrackNM(at, nose, node)*MetresPerNM < 30 {
				continue
			}
			off := Destination(node, cyyz05.CourseDeg+e.turnDeg, 150/MetresPerNM)
			return []Point{node, off, Destination(off, cyyz05.CourseDeg+90, 100/MetresPerNM)}
		}
		return nil
	}
}

var cyyz05Exits = exitsOff(runwayExit{700, 90}, runwayExit{1200, 90}, runwayExit{1800, 30}, runwayExit{2600, 90})

// touchedDown is an aircraft of perf on cyyz05's touchdown zone at its
// approach speed, rolling out, with the exits given.
func touchedDown(perf Performance, exit func(Point, float64) []Point) *Flight {
	return &Flight{State: State{Position: Destination(cyyz05.Threshold, cyyz05.CourseDeg, 400/MetresPerNM),
		HeadingDeg: cyyz05.CourseDeg, GroundspeedKts: perf.ApproachKts, AltitudeFt: 541, OnGround: true},
		Perf: perf, Phase: PhaseRollout, exit: exit, now: Progress{Runway: cyyz05, Landed: true}}
}

// turnsOff rolls f out until it leaves the centreline for its exit, and says
// how long that took, how far from the threshold and how fast.
func turnsOff(t *testing.T, f *Flight) (seconds int, alongM, kts float64) {
	t.Helper()
	seconds = advance(f, 180, func(f *Flight) bool { return f.Phase != PhaseRollout })
	require.Equal(t, PhaseTaxiing, f.Phase, "turning off")
	alongM = AlongTrackNM(cyyz05.Threshold, Destination(cyyz05.Threshold, cyyz05.CourseDeg, 1), f.State.Position) * MetresPerNM
	t.Logf("turned off %.0f m from the threshold at %.0f kt, %d s after touchdown", alongM, f.State.GroundspeedKts, seconds)
	return seconds, alongM, f.State.GroundspeedKts
}

// A narrowbody brakes for the high-speed exit past where it can make thirty
// knots, and takes it at thirty: off the runway inside fifty seconds, rather
// than braking to fifteen knots and then looking for a way off.
func TestANarrowbodyTakesTheHighSpeedExit(t *testing.T) {
	seconds, along, kts := turnsOff(t, touchedDown(narrowbody, cyyz05Exits))
	assert.InDelta(t, 1800, along, 60, "the high-speed exit")
	assert.InDelta(t, 30, kts, 3)
	assert.Less(t, seconds, 50)
}

// A turboprop stops shorter and is off at the first exit it can make,
// slowed for a right-angle turn.
func TestATurbopropTurnsOffEarlier(t *testing.T) {
	f := touchedDown(turboprop, cyyz05Exits)
	f.State.Position = Destination(cyyz05.Threshold, cyyz05.CourseDeg, 300/MetresPerNM)
	_, along, kts := turnsOff(t, f)
	assert.InDelta(t, 1200, along, 60, "the right-angle exit at 1,200 m")
	assert.LessOrEqual(t, kts, TaxiTurnKts+1, "slowed for a right-angle turn")
}

// A widebody needs more runway and rolls on to the next.
func TestAWidebodyRollsFurther(t *testing.T) {
	seconds, along, _ := turnsOff(t, touchedDown(widebody, cyyz05Exits))
	assert.Greater(t, along, 1800.0)
	assert.Less(t, seconds, 70)
}

// A light piston aircraft is off at the first exit.
func TestAPistonTurnsOffAtTheFirstExit(t *testing.T) {
	_, along, _ := turnsOff(t, touchedDown(piston, cyyz05Exits))
	assert.InDelta(t, 700, along, 60)
}

// An exit it cannot make is not braked for at maximum: the rollout slows
// normally and takes the next way off.
func TestAnExitTooCloseIsPassed(t *testing.T) {
	_, along, _ := turnsOff(t, touchedDown(narrowbody, exitsOff(runwayExit{500, 90}, runwayExit{2600, 90})))
	assert.InDelta(t, 2600, along, 60)
}

// An exit angled for the other direction is taken round its corner, not cut
// across. Into San Diego SKW3114 rolled out on 27 toward the exit angled for
// 09, a turn of 105 to 135 degrees back: the taxi joined the exit's first leg,
// which runs back alongside the runway, sped up to fifteen knots short of the
// corner and swung out wide of the taxiway, heading back down the runway.
func TestAnExitAngledBackIsTakenRoundItsCorner(t *testing.T) {
	for _, turn := range []float64{105, 135} {
		f := touchedDown(regional, exitsOff(runwayExit{1600, turn}))
		node := Destination(cyyz05.Threshold, cyyz05.CourseDeg, 1600/MetresPerNM)
		off := Destination(node, cyyz05.CourseDeg+turn, 150/MetresPerNM)
		widest := 0.0
		advance(f, 240, func(f *Flight) bool {
			if f.Phase != PhaseTaxiing {
				return false
			}
			along := AlongTrackNM(node, off, f.State.Position) * MetresPerNM
			if along >= 40 && along <= 140 {
				widest = math.Max(widest, math.Abs(CrossTrackNM(node, off, f.State.Position)*MetresPerNM))
			}
			return along > 140
		})
		require.Positive(t, widest, "the %.0f° exit taken", turn)
		assert.Less(t, widest, 3.0, "a %.0f° exit held %.0f m off its centreline", turn, widest)
	}
}
