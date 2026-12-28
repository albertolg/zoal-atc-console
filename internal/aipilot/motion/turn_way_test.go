package motion

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// inTheAirAt is an aircraft on a magnetic heading.
func inTheAirAt(headingDeg float64) *Flight {
	at := At(25.79, -80.1)
	return Airborne(State{Position: at, HeadingDeg: Wrap360(headingDeg + (&field{}).Variation(at)), GroundspeedKts: 210, AltitudeFt: 4000}, a320)
}

// turnedTo is how far f turns, right positive, until it is steady on the heading it was given.
func turnedTo(t *testing.T, f *Flight) float64 {
	t.Helper()
	headingDeg := f.now.HeadingDeg
	sum := 0.0
	for range 4 * 300 {
		before := f.State.HeadingDeg
		f.Advance(0.25)
		sum += AngleDiff(before, f.State.HeadingDeg)
		if math.Abs(AngleDiff(f.State.HeadingDeg, headingDeg)) < 0.1 && f.State.TurnRateDegPerSec == 0 && f.now.CircleDeg == 0 {
			return sum
		}
	}
	t.Fatalf("never steady on %.0f, on %.0f", headingDeg, f.State.HeadingDeg)
	return 0
}

// ABX583 at Miami on 27 December was told "turn right heading 075" and had come
// round to 240 when it acted: it turned left, the shorter way, into AAL2955.
func TestAHeadingIsTurnedToTheWayTold(t *testing.T) {
	for name, c := range map[string]struct {
		from float64
		to   int
		way  contract.TurnDirection
		want float64
	}{
		"right, the longer way":          {240, 75, contract.TurnRight, 195},
		"left, the longer way":           {85, 280, contract.TurnLeft, -165},
		"left past half a circle":        {110, 280, contract.TurnLeft, -190},
		"right, three quarters of one":   {90, 360, contract.TurnRight, 270},
		"right, the shorter way":         {10, 100, contract.TurnRight, 90},
		"no way told, the shorter":       {240, 75, contract.TurnEither, -165},
		"already past it, it turns back": {80, 90, contract.TurnLeft, 10},
		"on it already":                  {90, 90, contract.TurnRight, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := inTheAirAt(c.from)
			told(f, &field{}, contract.FlyHeading(c.to, c.way))
			assert.InDelta(t, c.want, turnedTo(t, f), 1)
			advance(f, 60, nil)
			assert.InDelta(t, 0, AngleDiff(f.State.HeadingDeg, f.now.HeadingDeg), 0.1, "and stays on it")
		})
	}
}

// One turning the other way when it is told comes round the way told.
func TestAHeadingStopsATurnTheOtherWay(t *testing.T) {
	f := inTheAirAt(290)
	told(f, &field{}, contract.FlyHeading(180, contract.TurnLeft))
	advance(f, 15, nil)
	require.Negative(t, f.State.TurnRateDegPerSec)
	from := f.State.HeadingDeg
	told(f, &field{}, contract.FlyHeading(75, contract.TurnRight))
	assert.InDelta(t, Wrap360(f.now.HeadingDeg-from), turnedTo(t, f), 1)
}

// Anything that says where to go next replaces the rest of a long turn.
func TestALongTurnIsReplaced(t *testing.T) {
	east := Destination(At(25.79, -80.1), 90, 20)
	for name, next := range map[string]func(f *Flight){
		"heading":          func(f *Flight) { told(f, &field{}, contract.FlyHeading(260, contract.TurnEither)) },
		"direct":           func(f *Flight) { f.Direct(east) },
		"procedure":        func(f *Flight) { f.Fly([]Leg{{Path: "DF", Fix: east, HasFix: true}}) },
		"approach":         func(f *Flight) { f.Approach(runway25) },
		"approach via fix": func(f *Flight) { f.ApproachFrom(runway25, "I25", []Leg{{Path: "IF", Fix: east, HasFix: true}}, 3000) },
		"missed approach": func(f *Flight) {
			f.Approach(runway25)
			f.now.Missed = []Leg{{Path: "DF", Fix: east, HasFix: true, AltitudeFt: 4000}}
			f.GoAround()
		},
		"approach cancelled": func(f *Flight) {
			f.Approach(runway25)
			f.BreakOff()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := inTheAirAt(240)
			told(f, &field{}, contract.FlyHeading(75, contract.TurnRight))
			advance(f, 10, nil)
			require.NotZero(t, f.now.CircleDeg)
			next(f)
			assert.Zero(t, f.now.CircleDeg)
			f.Advance(0.25)
			assert.Zero(t, f.now.CircleDeg)
		})
	}
}

// The turn goes on the way told on the console that flies the aircraft on.
func TestALongTurnSurvivesAHandover(t *testing.T) {
	for _, seconds := range []int{0, 5} {
		f := inTheAirAt(240)
		told(f, &field{}, contract.FlyHeading(75, contract.TurnRight))
		advance(f, seconds, nil)
		from := f.State.HeadingDeg
		kept, err := json.Marshal(f.Snapshot())
		require.NoError(t, err)
		var s Snapshot
		require.NoError(t, json.Unmarshal(kept, &s))
		f, err = Restore(s, nil)
		require.NoError(t, err)
		assert.InDelta(t, Wrap360(f.now.HeadingDeg-from), turnedTo(t, f), 1)
	}
}

// A heading given with the takeoff clearance is turned to once airborne, from the
// runway's heading and not from the way it faced at the hold line.
func TestATurnToldOnTheGroundBeginsInTheAir(t *testing.T) {
	f := clearedInTheLine(t)
	told(f, &field{}, contract.FlyHeading(20, contract.TurnLeft))
	advance(f, 400, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	require.Equal(t, PhaseAirborne, f.Phase)
	from := f.State.HeadingDeg
	assert.InDelta(t, -Wrap360(from-f.now.HeadingDeg), turnedTo(t, f), 1)
}
