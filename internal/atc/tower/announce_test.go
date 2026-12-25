package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Tower tells its frequency the runway in use has changed, through the one
// aircraft chosen to carry it.
func TestTowerTellsItsFrequencyTheFieldHasTurned(t *testing.T) {
	h := turnedTo07(t, nil)
	h.World(at("holdshort25", true))
	told, err := h.RunwayChanged(context.Background(), "CYOW 25 to 07", true)
	require.NoError(t, err)
	require.NotNil(t, told.Transmission)
	assert.Equal(t, "attention all aircraft, runway change, runway zero seven now in use.", told.Transmission.Text)
	assert.Equal(t, contract.CategoryBroadcast, told.Transmission.Category)
}
