package ground_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// heldForUnknownTraffic is a departure whose taxi request was answered "hold
// position" because something nobody can identify is on its route, and a model
// that then hears the pilot read the hold back.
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

// At CYYZ DAL114 was told to hold position for traffic and answered "Roger,
// we'll hold position, Delta Alpha Lima 114" twice; both were answered "say
// again", because the only readback Ground could check was a taxi
// instruction's. A hold read back is a hold acknowledged, and needs no answer.
func TestAHoldPositionReadBackIsAcknowledged(t *testing.T) {
	h := heldForUnknownTraffic(t, readBackCorrectly())

	result, err := h.Pilot(t.Context(), "roger, we'll hold position, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing to say to a pilot holding as told")
}

// What is read back is still checked against the hold. A pilot who reads back a
// taxi route they were never given has not acknowledged holding, and hears the
// hold again.
func TestSomethingElseReadBackOverAHoldGetsTheHoldAgain(t *testing.T) {
	h := heldForUnknownTraffic(t, readBackWrongly("instruction", "hold position", "taxi via alpha"))

	result, err := h.Pilot(t.Context(), "taxi runway two five via alpha, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "negative. hold position")
}

// Out of Toronto JZA838 was held for traffic and pressed "holding position,
// traffic" every five seconds for as long as it was held: the readback was
// accepted and stayed on the menu, and every press published a newer menu
// that offered it again. Read back, the hold is owed no more.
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
