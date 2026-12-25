package ground_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// heldForUnknownTraffic is a departure told to hold position for an
// unidentified target on its route, whose next transmission is a readback with
// this verdict.
func heldForUnknownTraffic(t *testing.T, verdict readbackVerdict) *scenario.Harness {
	t.Helper()
	model := &speaking{readback: verdict, turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "readback", Confidence: 0.92, Slots: map[string]string{}},
	}}
	unknown := target("unknown-1", "a2", scenarioNow)
	unknown.Identification = contract.IdentificationNone
	h := complexGroundHolding(t, model, newAuthority())
	h.World(seeing("gate12", unknown))

	held, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	return h
}

// A hold position read back is acknowledged and needs no answer.
func TestAHoldPositionReadBackIsAcknowledged(t *testing.T) {
	h := heldForUnknownTraffic(t, readBackCorrectly())

	result, err := h.Pilot(t.Context(), "roger, we'll hold position, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing to say to a pilot holding as told")
}

// The readback is checked against the hold. A pilot who reads back a taxi route
// they were not given has not acknowledged holding, and hears the hold again.
func TestSomethingElseReadBackOverAHoldGetsTheHoldAgain(t *testing.T) {
	h := heldForUnknownTraffic(t, readBackWrongly("instruction", "hold position", "taxi via alpha"))

	result, err := h.Pilot(t.Context(), "taxi runway two five via alpha, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "negative. hold position")
}

// Once a hold is read back it is no longer owed, so its readback button leaves
// the menu.
func TestAHoldReadBackLeavesTheMenu(t *testing.T) {
	h := heldForUnknownTraffic(t, readBackCorrectly())
	_, owed := h.ReadbackKey(t.Context())
	require.True(t, owed, "the hold is owed back once it is said")

	result, err := h.Pilot(t.Context(), "holding position, test one two three")
	require.NoError(t, err)
	require.Nil(t, result.Transmission)
	assert.True(t, groundState(t, h).HoldReadBack)

	_, owed = h.ReadbackKey(t.Context())
	assert.False(t, owed, "a hold read back is not offered to read back again")
}
