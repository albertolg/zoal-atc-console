package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Miami's 08L and its last two exits to the south, from the airport data.
var (
	runway08L = Runway{Ident: "08L", Threshold: At(25.802897, -80.301544), CourseDeg: 87.364, ElevationFt: 9, LengthM: 2620}
	exitL9    = []Point{at08L(1971, 0), at08L(2123, 39), at08L(2172, 86), at08L(2185, 122), at08L(2189, 183)}
	exitL10   = []Point{at08L(2610, 0), at08L(2609, 85), at08L(2609, 122), at08L(2608, 185)}
	// inL9 is where AAL2519 stood.
	inL9 = Neighbour{FlightID: "AAL2519", State: State{Position: at08L(2189, 127), HeadingDeg: 281, OnGround: true}}
)

// at08L is a point metres along 08L from its threshold and right of its centreline.
func at08L(along, right float64) Point {
	return Destination(Destination(runway08L.Threshold, runway08L.CourseDeg, along/MetresPerNM),
		runway08L.CourseDeg+90, right/MetresPerNM)
}

// rollingOut is AAL1088 where it was at 74 knots, with the exits given still ahead.
func rollingOut(exits ...[]Point) *Flight {
	exit := func(at Point, headingDeg float64) []Point {
		for _, route := range exits {
			if AlongTrackNM(at, Destination(at, headingDeg, 1), route[0])*MetresPerNM >= 30 {
				return append([]Point(nil), route...)
			}
		}
		return nil
	}
	return &Flight{State: State{Position: at08L(1585, 0), HeadingDeg: runway08L.CourseDeg, GroundspeedKts: 74, AltitudeFt: 9, OnGround: true},
		Perf: a320, Phase: PhaseRollout, exit: exit, now: Progress{Runway: runway08L, Landed: true}}
}

// leaves rolls f out among the others and off the runway: where along it that was,
// how near it came to any of them, and how long until it stopped.
func leaves(t *testing.T, f *Flight, others func(f *Flight) []Neighbour) (along, nearest float64, seconds int) {
	t.Helper()
	nearest = math.Inf(1)
	for seconds = 0; seconds < 240 && f.Phase != PhaseStopped; seconds++ {
		for range 4 {
			f.Traffic(others(f))
			if f.Phase == PhaseRollout {
				along = AlongTrackNM(runway08L.Threshold, at08L(2620, 0), f.State.Position) * MetresPerNM
			}
			f.Advance(0.25)
			for _, other := range f.traffic {
				nearest = min(nearest, DistanceNM(f.State.Position, other.State.Position)*MetresPerNM)
			}
		}
	}
	off := math.Abs(CrossTrackNM(runway08L.Threshold, at08L(2620, 0), f.State.Position)) * MetresPerNM
	require.Greater(t, off, 80.0, "clear of the runway")
	return along, nearest, seconds
}

func stay(others ...Neighbour) func(*Flight) []Neighbour {
	return func(*Flight) []Neighbour { return others }
}

// AAL1088 landed on 08L at Miami on 27 December and turned off into L9, where AAL2519
// had stood for minutes, and stopped 14 metres from it. It rolls on to L10.
func TestAnArrivalRollsPastAnExitSomebodyStandsIn(t *testing.T) {
	along, nearest, seconds := leaves(t, rollingOut(exitL9, exitL10), stay(inL9))
	assert.InDelta(t, 2610, along, 60, "off at L10")
	assert.Greater(t, nearest, 100.0)
	assert.Less(t, seconds, 90)
}

// One that stops in the exit after the wheels are down is seen before the turn.
func TestAnArrivalRollsPastAnExitTakenWhileItSlows(t *testing.T) {
	along, _, _ := leaves(t, rollingOut(exitL9, exitL10), func(f *Flight) []Neighbour {
		if f.Phase == PhaseRollout && DistanceNM(f.State.Position, exitL9[0])*MetresPerNM > 270 {
			return nil
		}
		return []Neighbour{inL9}
	})
	assert.InDelta(t, 2610, along, 60)
}

// Where rolling on would not do better, it turns off where it did before: at the
// first exit it can make.
func TestAnArrivalTakesTheFirstExitWhereTheNextIsNoBetter(t *testing.T) {
	inL10, passing := inL9, inL9
	inL10.State.Position = at08L(2609, 180)
	passing.State.GroundspeedKts = 12
	comingToL10 := passing
	comingToL10.State.Position = at08L(2560, 122)
	alongside := inL9
	alongside.State.Position = at08L(2100, 122)
	far := []Point{at08L(1971+exitRollOnM+100, 0), at08L(1971+exitRollOnM+100, 120)}
	for name, c := range map[string]struct {
		exits  [][]Point
		others []Neighbour
	}{
		"nobody about":                    {[][]Point{exitL9, exitL10}, nil},
		"somebody going through it":       {[][]Point{exitL9, exitL10}, []Neighbour{passing}},
		"somebody on the taxiway beside":  {[][]Point{exitL9, exitL10}, []Neighbour{alongside}},
		"no exit after it":                {[][]Point{exitL9}, []Neighbour{inL9}},
		"the next taken too":              {[][]Point{exitL9, exitL10}, []Neighbour{inL9, inL10}},
		"somebody taxiing up to the next": {[][]Point{exitL9, exitL10}, []Neighbour{inL9, comingToL10}},
		"the next too far on":             {[][]Point{exitL9, far}, []Neighbour{inL9}},
	} {
		t.Run(name, func(t *testing.T) {
			f := rollingOut(c.exits...)
			f.Traffic(c.others)
			advance(f, 120, func(f *Flight) bool { return f.Phase != PhaseRollout })
			require.Equal(t, PhaseTaxiing, f.Phase)
			assert.Equal(t, exitL9, f.taxi.now.Route)
		})
	}
}
