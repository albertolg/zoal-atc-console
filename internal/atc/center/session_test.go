package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "New flight" is a different journey: the aircraft is not identified any more.
func TestANewFlightForgetsTheLastOne(t *testing.T) {
	h := identified(t)
	require.True(t, centerState(t, h).Identified)

	ended, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Nil(t, ended.Transmission)
	assert.Equal(t, "center_flight_session_ended", ended.NoActionReason)
	assert.False(t, centerState(t, h).Identified)
}
