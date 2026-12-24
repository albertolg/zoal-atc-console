package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A clearance carries what it instructed as data, so a pilot the console flies
// itself can fly it without reading the words back out of English
// (docs/architecture/traffic.md, "Uplink elements"). The harness checks every
// transmission says what its elements carry; this checks they are there.
func TestAClearanceCarriesItsElements(t *testing.T) {
	h := clearing(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "8000",
	}), ottawaAirspace())

	result, err := h.Pilot(context.Background(), "delivery, test one two three, IFR to charlie yankee yankee zulu, eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	clearance := deliveryState(t, h).Clearance
	require.NotNil(t, clearance)

	require.Len(t, result.Transmission.Elements, 1, result.Transmission.Text)
	cleared := result.Transmission.Elements[0]
	assert.Equal(t, contract.ElementClearedAsFiled, cleared.Kind)
	assert.Equal(t, "CYYZ", cleared.Fix)
	assert.Equal(t, clearance.Squawk, cleared.Squawk)
	require.NotNil(t, cleared.Altitude)
	assert.Equal(t, contract.FeetOf(8000), *cleared.Altitude)
}
