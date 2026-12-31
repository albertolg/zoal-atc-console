package fleet

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	centre = contract.FrequencyHz(132_450_000)
	other  = contract.FrequencyHz(127_200_000)
)

func TestAFlightOnThePilotsChannelIsHeardToEightyMiles(t *testing.T) {
	pilots := []realPilot{{Position: ottawa, Channel: centre}}
	d, heard := nearestHearingNM(pilots, milesEast(70), centre)
	assert.True(t, heard)
	assert.InDelta(t, 70, d, 0.01)
	_, heard = nearestHearingNM(pilots, milesEast(70), other)
	assert.False(t, heard, "another channel is not heard")
	_, heard = nearestHearingNM(pilots, milesEast(70), 0)
	assert.False(t, heard, "an aircraft on no channel is not heard")
	_, heard = nearestHearingNM([]realPilot{{Position: ottawa}}, milesEast(10), 0)
	assert.False(t, heard, "a destination ahead listens to nothing")
}

func TestAHeardFlightIsKeptUntilItLeavesTheRingOrTheChannel(t *testing.T) {
	pilots := []realPilot{{Position: ottawa, Channel: centre}}
	assert.True(t, stillFlown(pilots, milesEast(33), other), "inside the bubble, whatever its channel")
	assert.False(t, stillFlown(pilots, milesEast(40), other), "handed off the channel outside the bubble: it goes")
	assert.True(t, stillFlown(pilots, milesEast(84), centre), "on the channel, inside the hysteresis")
	assert.False(t, stillFlown(pilots, milesEast(86), centre), "on the channel past the ring: it goes quiet")
	assert.False(t, stillFlown(nil, ottawa, centre), "no pilots, nothing flown")
}

func TestChooseHeardTakesTheNearestOnTheChannelUpToItsCap(t *testing.T) {
	pilots := []realPilot{{Position: ottawa, Channel: centre}, {Position: milesEast(500)}}
	candidates := []heardCandidate{
		{candidate{ID: "far", Position: milesEast(75)}, centre},
		{candidate{ID: "past", Position: milesEast(90)}, centre},
		{candidate{ID: "off", Position: milesEast(40)}, other},
		{candidate{ID: "near", Position: milesEast(45)}, centre},
		{candidate{ID: "ahead", Position: milesEast(540)}, centre},
	}
	ids := func(hs []heardCandidate) []string {
		var out []string
		for _, h := range hs {
			out = append(out, h.ID)
		}
		return out
	}
	assert.Equal(t, []string{"near", "far"}, ids(chooseHeard(pilots, candidates, heardRoom(pilots, 0), nil)),
		"a destination ahead hears nothing, and another channel is not chosen")

	assert.Equal(t, []string{"near"}, ids(chooseHeard(pilots, candidates, heardRoom(pilots, 0), map[contract.FrequencyHz]int{centre: channelCap - 1})),
		"one more fits on the channel")
	assert.Empty(t, chooseHeard(pilots, candidates, heardRoom(pilots, 0), map[contract.FrequencyHz]int{centre: channelCap}))
	assert.Equal(t, []string{"near"}, ids(chooseHeard(pilots, candidates, heardRoom(pilots, fleetCap-1), nil)), "one more fits in the fleet")
	assert.NotNil(t, chooseHeard(pilots, candidates, heardRoom(pilots, fleetCap), nil))
	assert.Empty(t, chooseHeard(pilots, candidates, heardRoom(pilots, fleetCap), nil))

	var many []heardCandidate
	for i := range 2 * channelCap {
		many = append(many, heardCandidate{candidate{ID: fmt.Sprintf("c%02d", i), Position: milesEast(40 + float64(i))}, centre})
	}
	assert.Len(t, chooseHeard(pilots, many, heardRoom(pilots, 0), nil), channelCap, "a busy corridor fills the channel and no more")
}
