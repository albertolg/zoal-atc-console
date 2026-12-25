package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// "New flight" starts a different journey, and this position forgets the last
// one.
func TestANewFlightForgetsTheLastOne(t *testing.T) {
	h := working(t, contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{}, nil
	}))

	ended, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Nil(t, ended.Transmission)
	assert.Equal(t, "oceanic_flight_session_ended", ended.NoActionReason)
	assert.Equal(t, uint64(0), oceanicState(t, h).PilotTurns)
}
