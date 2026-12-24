package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A climb carries what it instructed as data (docs/architecture/traffic.md,
// "Uplink elements"): twelve thousand is feet below Ottawa's transition
// altitude, as it is said.
func TestAClimbCarriesItsElement(t *testing.T) {
	h := climbingOut(t, "climb and maintain seven thousand, test one two three")

	h.World(squawking(out(10, 45, 6500), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.NotEmpty(t, result.Transmission.Elements, result.Transmission.Text)
	assert.Equal(t, contract.Climb(contract.FeetOf(12000)), result.Transmission.Elements[0])
}
