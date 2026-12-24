package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
)

// Gander's published area runs east to 25°W and Shanwick's west to 35°W, and
// between the two Shanwick's is the smaller.
func overlappingAreas(longitude float64) []contract.StationView {
	shanwickArea := contract.StationView{
		ID: "EGGX_OCEANIC", Facility: "EGGX", Name: "Shanwick Oceanic",
		Role: contract.RoleOceanic, FrequencyHz: shanwick,
	}
	ganderArea := contract.StationView{
		ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic",
		Role: contract.RoleOceanic, FrequencyHz: gander,
	}
	var out []contract.StationView
	if longitude >= -35 {
		out = append(out, shanwickArea)
	}
	if longitude <= -25 {
		out = append(out, ganderArea)
	}
	return out
}

// Airspace is delegated to one controller at a time (FAA JO 7110.65 2-1-14,
// 5-4-5). Two oceanic areas overlapping in the published files is not the
// boundary between them: the aircraft stays with Gander until Gander's own
// area ends.
func TestAnOverlappingOceanicAreaIsNotABoundary(t *testing.T) {
	h, err := scenarioFor(oceanic.Dependencies{
		Model: judging("unknown", 0.9, nil),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
			covering := overlappingAreas(longitude)
			return covering[0], len(covering) > 0, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, _, longitude, _ float64) ([]contract.StationView, error) {
			return overlappingAreas(longitude), nil
		}),
	})
	require.NoError(t, err)

	beyond := crossesFrom(t, h, -30)
	assert.Contains(t, beyond.Transmission.Text, "contact Shanwick Oceanic")
}
