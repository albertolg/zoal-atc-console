package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot asking for the frequency change is asking whether the handoff is due.
// At CYUL "request frequency change to Montreal Approach" was stood by and then
// told Center had no information on that.
func TestAFrequencyChangeRequestIsAnsweredWithTheHandoffWhenItIsDue(t *testing.T) {
	h := identified(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})
	h.World(flying(-74, 9000, 90))

	result, err := h.Pilot(context.Background(), "center, request frequency change to approach")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Ottawa Terminal one two eight point one seven five.",
		result.Transmission.Text)
	assert.Equal(t, string(contract.RoleApproach), centerState(t, h).HandedTo)
}

// Asked before this position would have sent them anywhere, the pilot stays.
func TestAFrequencyChangeRequestTooEarlyIsToldToRemain(t *testing.T) {
	h := identified(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})

	result, err := h.Pilot(context.Background(), "center, request frequency change")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, remain this frequency.", result.Transmission.Text)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// Already handed on and asking again, the pilot missed it: say it again.
func TestAFrequencyChangeRequestAfterTheHandoffRepeatsIt(t *testing.T) {
	h := identified(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})
	handed, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)

	again, err := h.Pilot(context.Background(), "center, say again the frequency")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, handed.Transmission.Text, again.Transmission.Text)
}
