package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A pilot asking for a frequency change is asking whether the handoff is due.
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

// Before the handoff is due, the pilot is told to remain.
func TestAFrequencyChangeRequestTooEarlyIsToldToRemain(t *testing.T) {
	h := identified(t, judgementStub{Intent: "frequency_change_request", Confidence: 0.93})

	result, err := h.Pilot(context.Background(), "center, request frequency change")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, remain this frequency.", result.Transmission.Text)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// A pilot already handed on who asks again missed it, so it is said again.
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
