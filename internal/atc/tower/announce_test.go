package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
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

// Denver lands on two runways and departs from two others, and is told so.
func TestTowerNamesTheLandingAndTheDepartingRunways(t *testing.T) {
	for name, tc := range map[string]struct {
		field contract.RunwayInUse
		said  string
	}{
		"apart": {contract.RunwayInUse{Runway: "34L", Landing: []string{"35R", "35L"}, Departing: []string{"34L", "34R"}},
			"landing runways three five left and three five right, departing runways three four left and three four right."},
		"three and one": {contract.RunwayInUse{Runway: "10", Landing: []string{"08L", "09R", "10"}, Departing: []string{"08R"}},
			"landing runways zero eight left, zero niner right and one zero, departing runway zero eight right."},
		"the same two": {contract.RunwayInUse{Runway: "16L", Landing: []string{"16L", "16R"}, Departing: []string{"16R", "16L"}},
			"landing and departing runways one six left and one six right."},
	} {
		t.Run(name, func(t *testing.T) {
			h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
				Model: judging("departure_request", 0.95, nil), Surfaces: surfaces(), Runways: newAuthority(),
				Stations: stations(), Weather: reporting(observedAt, contract.Wind{DirectionDeg: 70, SpeedKts: 8}),
				Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
					return tc.field, true, nil
				}),
			})
			h.World(at("holdshort25", true))
			told, err := h.RunwayChanged(t.Context(), "CYOW 25 to 07", true)
			require.NoError(t, err)
			require.NotNil(t, told.Transmission)
			assert.Equal(t, "attention all aircraft, runway change, "+tc.said, told.Transmission.Text)
		})
	}
}
