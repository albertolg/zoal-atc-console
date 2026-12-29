package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// UAL318 stood across Mike at Denver, 205 degrees, waiting for its route, and AAL1313 came
// up Mike at 15 knots and taxied through it (28 Dec).
func TestATaxiStopsShortOfAnAircraftStandingAcrossIt(t *testing.T) {
	start, across := At(39.84400, -104.66248), At(39.84880, -104.66244)
	f := &Flight{State: State{Position: start, HeadingDeg: 0, OnGround: true}, Perf: a320, Phase: PhaseStopped}
	f.Taxi([]Point{start, At(39.85300, -104.66244)}, nil)
	stands := State{Position: across, HeadingDeg: 205, OnGround: true}
	f.Traffic([]Neighbour{{State: stands}})
	for range 480 {
		f.Advance(0.25)
	}
	gap := DistanceNM(f.State.Position, across) * MetresPerNM
	assert.Less(t, f.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, gap, 50.0)
	assert.Less(t, gap, FollowM+20)

	f.Traffic([]Neighbour{{State: stands, Parked: true}})
	for range 120 {
		f.Advance(0.25)
	}
	assert.Greater(t, f.State.GroundspeedKts, 5.0, "one on its stand is in nobody's way")
}

// Two nose to nose both wait, and when nobody has found them another way one goes and the
// other lets it.
func TestTwoNoseToNoseDoNotWaitForEver(t *testing.T) {
	west := At(39.85, -104.67)
	east := metres(west, 90, 60)
	a := standing(west, 90, []Point{west, metres(west, 90, 1000)}, nil)
	b := standing(east, 270, []Point{east, metres(east, 270, 1000)}, nil)
	together(a, b, facedWaitS-10)
	assert.Less(t, DistanceNM(a.State.Position, west)*MetresPerNM, 5.0)
	assert.Less(t, DistanceNM(b.State.Position, east)*MetresPerNM, 5.0)
	together(a, b, 240)
	assert.Greater(t, DistanceNM(a.State.Position, west)*MetresPerNM, 500.0)
	assert.Greater(t, DistanceNM(b.State.Position, east)*MetresPerNM, 500.0)
}
