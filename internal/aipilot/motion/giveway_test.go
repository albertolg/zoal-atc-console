package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// gatesLane is an aircraft taxiing north 150 m up the gates' lane to taxiway
// Bravo, then west along Bravo, with another coming west along Bravo from 180 m
// east of the join at taxi speed.
func gatesLane(giveWay bool) (f *Flight, join Point, other State) {
	start := At(32.7330, -117.1970)
	join = Destination(start, 0, 150/MetresPerNM)
	west := Destination(join, 270, 400/MetresPerNM)
	f = Parked(start, 0, 17, a320)
	f.Phase = PhaseStopped
	taxi := contract.Element{Kind: contract.ElementTaxi, Runway: "9", Route: []geo.Point{start, join, west}}
	if giveWay {
		taxi.GiveWayAt = &join
	}
	f.Obey([]contract.Element{taxi}, "KSAN", &field{})
	other = State{Position: Destination(join, 90, 180/MetresPerNM), HeadingDeg: 270, GroundspeedKts: 15, OnGround: true}
	return f, join, other
}

// closest flies both until the one giving way is well along Bravo, and says
// how near they came and whether it got there.
func closest(f *Flight, join Point, other State) (nearest float64, along bool) {
	nearest = math.Inf(1)
	for range 240 {
		other.Position = Destination(other.Position, other.HeadingDeg, other.GroundspeedKts*mpsPerKt/MetresPerNM)
		f.Traffic([]Neighbour{{State: other}})
		f.Advance(1)
		nearest = math.Min(nearest, DistanceNM(f.State.Position, other.Position)*MetresPerNM)
		if DistanceNM(f.State.Position, join)*MetresPerNM > 100 && f.taxi != nil && f.taxi.now.Next >= 2 {
			return nearest, true
		}
	}
	return nearest, false
}

func TestAnAircraftToldToGiveWayWaitsForTheTrafficToPass(t *testing.T) {
	f, join, other := gatesLane(true)
	nearest, along := closest(f, join, other)
	require.True(t, along, "and goes on once it is past")
	assert.Greater(t, nearest, GiveWayStopM-10, "never nearer than its stop short of the join")
}

// Without the instruction it pulls out in front of the other.
func TestWithoutGivingWayItPullsOutInFront(t *testing.T) {
	f, join, other := gatesLane(false)
	nearest, _ := closest(f, join, other)
	assert.Less(t, nearest, 40.0)
}

// Nothing coming: no stop at all.
func TestAJoinWithNothingComingIsNotWaitedAt(t *testing.T) {
	f, join, _ := gatesLane(true)
	parked := State{Position: Destination(join, 90, 400/MetresPerNM), HeadingDeg: 270, OnGround: true}
	stopped := 0
	for range 60 {
		f.Traffic([]Neighbour{{State: parked}})
		f.Advance(1)
		if f.State.GroundspeedKts < 1 && f.taxi != nil && f.taxi.now.Next < 2 {
			stopped++
		}
	}
	assert.LessOrEqual(t, stopped, 2, "only the start")
}

func TestAMergeReleaseOnlyPassesTheNamedAircraftHoldingClear(t *testing.T) {
	f, join, _ := gatesLane(true)
	waiting := Neighbour{FlightID: "yielding", State: State{OnGround: true, Position: metres(join, 90, 52)}}
	f.Traffic([]Neighbour{waiting})
	f.Advance(1)
	f.HoldPosition()
	wrongJoin := metres(join, 0, 100)
	goOn := contract.Element{Kind: contract.ElementContinueTaxi, GiveWayAt: &wrongJoin, Passing: "yielding"}
	f.Obey([]contract.Element{goOn}, "", nil)
	require.True(t, f.now.Paused)
	goOn.GiveWayAt = &join
	f.Obey([]contract.Element{goOn}, "", nil)
	require.False(t, f.now.Paused)
	require.False(t, f.joinBusy(join))
	f.Traffic([]Neighbour{waiting, {FlightID: "third", State: waiting.State}})
	require.True(t, f.joinBusy(join))
	waiting.State.Position = join
	f.Traffic([]Neighbour{waiting})
	require.True(t, f.joinBusy(join), "occupied pavement")
}
