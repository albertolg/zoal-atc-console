package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The channels flown for are the ones somebody listens on: two pilots on one
// channel are one, and a destination ahead of a pilot is on none.
func TestTheChannelsListenedOnAreThePilotsOwn(t *testing.T) {
	pilots := []realPilot{{Position: ottawa, Channel: centre}, {Position: milesEast(20), Channel: centre},
		{Position: milesEast(40), Channel: other}, {Position: milesEast(300)}}
	assert.Equal(t, map[contract.FrequencyHz]bool{centre: true, other: true}, pilotChannels(pilots))
	assert.Empty(t, pilotChannels([]realPilot{{Position: ottawa}}))
}

// Two flights heard as near as each other are taken by ID, so the last place
// on a channel does not go by the order they were found in.
func TestEquallyNearHeardFlightsAreChosenByTheirID(t *testing.T) {
	at := milesEast(50)
	first := heardCandidate{ID: "a", Position: at, Channel: centre}
	second := heardCandidate{ID: "b", Position: at, Channel: centre}
	pilots := []realPilot{{Position: ottawa, Channel: centre}}
	held := map[contract.FrequencyHz]int{centre: channelCap - 1}

	assert.Equal(t, []heardCandidate{first}, chooseHeard(pilots, []heardCandidate{second, first}, heardRoom(pilots, 0), held))
	assert.Equal(t, []heardCandidate{first}, chooseHeard(pilots, []heardCandidate{first, second}, heardRoom(pilots, 0), held))
	assert.Equal(t, channelCap-1, held[centre], "the caller's count is its own")
}

// Only a flight somebody would hear, on a channel that is full, is held out by it: not
// one past the ring, one on a channel with room, or one the fleet has no room for.
func TestAFullChannelHoldsOutTheFlightsHeardOnIt(t *testing.T) {
	pilots := []realPilot{{Position: ottawa, Channel: centre}, {Position: ottawa, Channel: other}}
	near := heardCandidate{candidate{ID: "near", Position: milesEast(45)}, centre}
	far := heardCandidate{candidate{ID: "far", Position: milesEast(75)}, centre}
	past := heardCandidate{candidate{ID: "past", Position: milesEast(90)}, centre}
	off := heardCandidate{candidate{ID: "off", Position: milesEast(45)}, other}
	all := []heardCandidate{near, far, past, off}

	held := map[contract.FrequencyHz]int{centre: channelCap - 1}
	assert.Equal(t, []heardCandidate{far}, heldOutByChannel(pilots, all, []heardCandidate{near}, held))
	assert.Empty(t, heldOutByChannel(pilots, all, nil, held), "the fleet is full, not the channel")
}
