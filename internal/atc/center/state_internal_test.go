package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A centre's private state can be wrong in two ways: written by a console on
// another schema, or read as another position's.

// State survives the round trip whole, because a repeated input reads the state
// written before it rather than deciding again.
func TestAPrivateStateSurvivesTheRoundTrip(t *testing.T) {
	assigned := Assignment{ID: "cx-1", AltitudeFt: 38000, Heard: true, ReadBack: true}
	state := initialState()
	state.Identified, state.IdentifiedBy = true, "CZUL_CTR"
	state.ReportedAltitudeFt, state.ReportedFromFt = 38000, 36000
	state.Assigned = &assigned
	state.HandedTo, state.HandedFrom = "CZUL_APP", "CZUL_CTR"
	state.PilotTurns, state.LastIntent = 4, "altitude_request"
	state.AlsoHeard = []string{"request_direct"}

	got, err := decodeState(encodeState(state))
	require.NoError(t, err)
	assert.Equal(t, state, got)
}

// State on another schema is refused rather than read as this one. No migration
// is needed: Center decided nothing that shipped on schema 1.
func TestAStateOnAnotherSchemaIsRefused(t *testing.T) {
	_, err := decodeState(encodeState(State{SchemaVersion: stateSchema + 1}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schema")

	_, err = decodeState([]byte("{not json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decode private state")
}

// Every centre a flight crosses shares one state, so a recorded handoff counts
// only for the position that made it.
func TestAHandoffIsThisPositionsOrNobodyElse(t *testing.T) {
	handed := State{HandedTo: "CZUL_APP", HandedFrom: "CZUL_CTR"}
	assert.True(t, handed.handedOnBy("CZUL_CTR"), "the position that said it")
	assert.False(t, handed.handedOnBy("CZUL_APP"), "the position it was handed to")
	assert.False(t, handed.handedOnBy("KZLA_CTR"), "a third centre")

	nothing := initialState()
	assert.False(t, nothing.handedOnBy("CZUL_CTR"), "nothing handed on yet")

	// State with no recorded station was written by an older console. Treating
	// the handoff as this position's own stops the aircraft being handed on
	// twice.
	older := State{HandedTo: "CZUL_APP"}
	assert.True(t, older.handedOnBy("CZUL_APP"))
	assert.True(t, older.handedOnBy("KZLA_CTR"))
}
