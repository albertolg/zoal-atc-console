package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level assigned carries what it instructed as data
// (docs/architecture/traffic.md, "Uplink elements").
func TestALevelAssignedCarriesItsElement(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))

	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, []contract.Element{contract.Climb(contract.FlightLevelOf(370))}, result.Transmission.Elements)
}
