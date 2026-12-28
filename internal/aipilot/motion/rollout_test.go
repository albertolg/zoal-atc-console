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
// knots, and takes it at thirty: off the runway inside fifty seconds.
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
// across. It turns back 105 to 135 degrees, and its first leg runs alongside
// the runway, so joining that leg part-way would skip the corner.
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

// charlie1 is the way off 27R that SKW6228 took at O'Hare (kord/23, minute 35), from
// where it was: a high-speed exit in short bends to its hold line.
var (
	runway27R = Runway{Ident: "27R", Threshold: At(42.00286, -87.89890), CourseDeg: 270, ElevationFt: 666, LengthM: 2286}
	charlie1  = []Point{At(42.0028, -87.9216), At(42.0024, -87.9237), At(42.0020, -87.9249), At(42.0018, -87.9253), At(42.00135, -87.9258)}
)

// landed27R rolls SKW6228 out from where it touched down until it is 75 metres off
// the centreline of 27R, and then to a stop. It says how long the first took, and how
// far it was from the end of its way off when it stopped.
func landed27R(t *testing.T, others ...Neighbour) (seconds, shortM, fastest float64) {
	t.Helper()
	f := &Flight{State: State{Position: At(42.00286, -87.9059), HeadingDeg: 270, GroundspeedKts: 129, AltitudeFt: 666, OnGround: true},
		Perf: regional, Phase: PhaseRollout, now: Progress{Runway: runway27R, Landed: true},
		exit: func(at Point, _ float64) []Point {
			if at.LongitudeDeg < charlie1[0].LongitudeDeg {
				return nil
			}
			return append([]Point(nil), charlie1...)
		}}
	far := Destination(runway27R.Threshold, runway27R.CourseDeg, 1)
	for clock := 0.0; clock < 240 && f.Phase != PhaseStopped; clock += 0.25 {
		f.Traffic(others)
		f.Advance(0.25)
		off := math.Abs(CrossTrackNM(runway27R.Threshold, far, f.State.Position)) * MetresPerNM
		if seconds == 0 && off >= 75 {
			seconds = clock
		}
		if off >= 20 {
			fastest = math.Max(fastest, f.State.GroundspeedKts)
		}
		if len(others) > 0 && f.State.GroundspeedKts == 0 {
			break
		}
	}
	return seconds, DistanceNM(f.State.Position, charlie1[len(charlie1)-1]) * MetresPerNM, fastest
}

// SKW6228 slowed to 15 knots at the start of the exit and was clear of 27R 70 seconds
// after it touched down. ACA501 was sent around four seconds before that.
func TestAHighSpeedExitIsRolledAlongAtItsSpeed(t *testing.T) {
	seconds, shortM, fastest := landed27R(t)
	t.Logf("clear after %.0f s, at up to %.0f kt, stopped %.0f m from the hold line", seconds, fastest, shortM)
	assert.Less(t, seconds, 57.0)
	assert.InDelta(t, 30, fastest, 3)
	assert.Less(t, shortM, 25.0, "it stops where the way off ends")
}

// With another aircraft standing at the hold line it slows to taxi and stops behind it.
func TestAHighSpeedExitIsNotRolledAlongTowardAnother(t *testing.T) {
	standing := Neighbour{FlightID: "RPA3448", State: State{Position: charlie1[len(charlie1)-1], HeadingDeg: 225, OnGround: true}}
	_, shortM, _ := landed27R(t, standing)
	assert.Greater(t, shortM, 60.0)
}
