package departure_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Out of CYUL the check-in answer went out with four traffic calls behind it
// in sixteen milliseconds: position reports had queued behind the judgement,
// and each one became a transmission. An advisory waits for the frequency.
func TestTrafficWaitsAfterTheLastTransmission(t *testing.T) {
	h := identified(t)
	_, err := h.World(alongside(out(6, 45, 3000), "track-a", 50, 11, 3400)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	queued, err := h.Advance(time.Second).World(alongside(out(6, 45, 3000), "track-b", 40, 11.5, 3400)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, queued.Transmission)
	assert.Equal(t, "departure_traffic_waits_its_turn", queued.NoActionReason)
	state := departureState(t, h)
	assert.False(t, state.Called("track-b"), "not dropped")

	later, err := h.Advance(30*time.Second).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Contains(t, later.Transmission.Text, "traffic, twelve o'clock")
}

// A climb just given has the frequency too. The traffic is below and the climb
// leaves it, so this is an advisory rather than an alert, which never waits.
func TestTrafficWaitsAfterAClimb(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, departureState(t, h).Climb)

	result, err := h.Advance(5*time.Second).World(alongside(out(6, 45, 3000), "track-a", 75, 2, 1800)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_traffic_waits_its_turn", result.NoActionReason)
}

// Out of CYUL "proceed direct FAWNS, resume own navigation" was read back,
// judged resume_own_navigation, and answered "resume own navigation" — then
// that readback with "roger". Saying the direct back is its readback.
func TestReadingBackADirectIsNotARequestToResume(t *testing.T) {
	h := vectoredAndReadBack(t, vectorsOnlySID(), "CYOW4", "",
		judgementStub{Intent: "resume_own_navigation", Confidence: 0.93})
	direct, err := h.World(out(8, 230, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, direct.Transmission.Text, "resume own navigation")

	result, err := h.Pilot(context.Background(), "direct TUKIR, resume own navigation, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_readback_correct", result.NoActionReason)
	assert.True(t, departureState(t, h).Vector.ReadBack)
}
