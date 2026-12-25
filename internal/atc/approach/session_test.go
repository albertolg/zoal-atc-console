package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "New flight" is a different journey, so the aircraft has to be identified
// again.
func TestANewFlightForgetsTheLastOne(t *testing.T) {
	h := arriving(t)
	require.True(t, approachState(t, h).Identified)

	ended, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Nil(t, ended.Transmission)
	assert.Equal(t, "approach_flight_session_ended", ended.NoActionReason)
	assert.False(t, approachState(t, h).Identified)
}
