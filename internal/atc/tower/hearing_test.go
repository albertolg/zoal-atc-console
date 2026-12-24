package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A transmission is often two things, and Tower answers the one its own
// priority puts first rather than the one the model happened to list first.
// A readback with a go-around behind it is a go-around: the runway goes back
// and the aircraft goes to Approach, as if "going around" had been said alone.
func TestAGoAroundSaidBehindAReadbackIsTheGoAround(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{
		Intent: "readback", Confidence: 0.9, Slots: map[string]string{"runway": "25"},
		Also: []judgementStub{{Intent: "going_around", Confidence: 0.95}},
	})

	result, err := h.World(at("shortfinal25", false)).
		Pilot(context.Background(), "cleared to land two five, going around, going around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger, fly runway heading, contact Approach one two eight point one seven five.",
		result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
	handed := coordinated(t, result.Coordination, "tower.handoff")
	assert.Equal(t, contract.RoleApproach, handed.To)
	assert.Equal(t, []string{"readback"}, towerState(t, h).AlsoHeard,
		"the act not answered is recorded, not dropped")
}

// A mumbled first act with a confident go-around behind it is not a
// transmission in doubt: the go-around is what is answered, never "say again".
func TestAConfidentGoAroundBehindAnUnsureActIsNotSaidAgain(t *testing.T) {
	h, runways, _ := clearedToLand(t, judgementStub{
		Intent: "inbound_report", Confidence: 0.3,
		Also: []judgementStub{{Intent: "going_around", Confidence: 0.95}},
	})

	result, err := h.World(at("shortfinal25", false)).Pilot(context.Background(), "mumble two five, going around")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "contact Approach")
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held)
}

// One act is still one act: a transmission naming nothing behind it leaves
// nothing recorded beside it.
func TestOneActLeavesNothingBesideIt(t *testing.T) {
	h, _, _ := clearedToLand(t)
	assert.Empty(t, towerState(t, h).AlsoHeard)
}
