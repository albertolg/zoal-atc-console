package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What a departure waits for, at each step to the runway.
func TestADepartureSaysWhatItWaitsFor(t *testing.T) {
	waits := func(f *Flight, want Waiting, neighbour string) {
		t.Helper()
		s, onGround := f.Standing()
		require.True(t, onGround)
		assert.Equal(t, want, s.Waiting)
		assert.Equal(t, neighbour, s.Neighbour)
	}
	f := clearedInTheLine(t)
	waits(f, WaitingNothing, "")
	in := Destination(f.State.Position, f.State.HeadingDeg, 60/MetresPerNM)
	f.Traffic([]Neighbour{{FlightID: "in front", State: State{Position: in, HeadingDeg: f.State.HeadingDeg, OnGround: true}}})
	waits(f, WaitingTraffic, "in front")
	f.Traffic(nil)

	told(f, &field{}, holdPosition)
	waits(f, WaitingHoldPosition, "")

	told(f, &field{}, lineUp25)
	advance(f, 400, settled)
	require.Equal(t, PhaseLinedUp, f.Phase)
	waits(f, WaitingClearance, "")
	s, _ := f.Standing()
	assert.Equal(t, "25", s.Runway)

	told(f, &field{}, clearedOnto25)
	waits(f, WaitingNothing, "")
	advance(f, 60, func(f *Flight) bool { return f.Phase == PhaseAirborne })
	_, onGround := f.Standing()
	assert.False(t, onGround)

	west, join, _ := gatesLane(true)
	at := State{Position: Destination(join, 90, 40/MetresPerNM), HeadingDeg: 270, OnGround: true}
	west.Traffic([]Neighbour{{FlightID: "at the join", State: at}})
	advance(west, 60, nil)
	waits(west, WaitingJoin, "at the join")
}
