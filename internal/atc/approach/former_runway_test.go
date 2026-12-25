package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The ILS is published for the runway's current number. A pilot who asks for it
// by the former number on the simulator's signs is given it, and hears the one
// on the chart.
func TestTheILSAskedForByTheRunwaysOldNumberIsFound(t *testing.T) {
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	threshold := threshold08R
	threshold.Former = "07R"
	model := requestingTheILS()
	model.turns[1].Slots = map[string]string{"approach": "ils", "runway": "07R"}
	deps := at08R(model, field, threshold)
	deps.Weather = marginal()
	h := placedAndCheckedIn(t, deps, relativeTo(-10, 4, 250, 8000))

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero seven right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "ILS runway zero eight right")
	assert.NotContains(t, result.Transmission.Text, "zero seven")
}
