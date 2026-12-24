package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A taxi carries what it instructed as data: where to, the taxiways, the
// path over the diagram as points and the runway to stop before
// (docs/architecture/traffic.md, "Uplink elements").
func TestATaxiCarriesItsElements(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 25"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Len(t, result.Transmission.Elements, 1, result.Transmission.Text)
	taxi := result.Transmission.Elements[0]
	assert.Equal(t, contract.ElementTaxi, taxi.Kind)
	assert.Equal(t, "25", taxi.Runway)
	assert.Equal(t, []string{"C", "A", "B"}, taxi.Taxiways)
	assert.Equal(t, []string{"14"}, taxi.HoldShort)
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Len(t, taxi.Route, len(state.Taxi.Path), "one point for every node of the path")
}
