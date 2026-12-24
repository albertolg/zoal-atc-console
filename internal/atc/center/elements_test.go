package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The climb on check-in carries what it instructed as data: FL340, a flight
// level because it is above eighteen thousand, as it is said
// (docs/architecture/traffic.md, "Uplink elements").
func TestTheClimbOnCheckInCarriesItsElement(t *testing.T) {
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 270))

	result, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.Identified(contract.Climb(contract.FlightLevelOf(340))), result.Transmission.Elements,
		"radar contact, and the climb")
}
