package center_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// alongTheBorder is Toronto's sky with a corner of Minneapolis's across it
// from 86 to 86.9 west: some thirty-eight miles, five minutes at 440 knots,
// and Minneapolis's again west of westOfMinneapolis.
func alongTheBorder(westOfMinneapolis float64) contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
		if (longitude <= -86 && longitude > -86.9) || longitude <= westOfMinneapolis {
			return contract.StationView{
				ID: "KZMP_CTR", Facility: "KZMP", Name: "MINNEAPOLIS",
				Role: contract.RoleCenter, FrequencyHz: 118050000,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
			Role: contract.RoleCenter, FrequencyHz: 124025000,
		}, true, nil
	})
}

func torontoCentre(t *testing.T, sky contract.Airspace) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}), Airspace: sky,
		Strips: departing(40000, 40000),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 124025000})
	h.Tune(124025000).World(flying(-85, 40000, 270))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))
	return h
}

// An aircraft that crosses a corner of the next centre's airspace and is back
// within ten minutes is kept.
func TestACornerOfTheNextCentresSkyIsNoHandoff(t *testing.T) {
	h := torontoCentre(t, alongTheBorder(-200))
	for _, longitude := range []float64{-85.5, -85.9, -86.1, -86.4, -86.7, -86.95, -87.3} {
		said := observed(t, h, flying(longitude, 40000, 270))
		if said != nil {
			assert.NotContains(t, said.Text, "Minneapolis", "at %v", longitude)
		}
	}
}

// An aircraft entering the next centre's airspace to stay is handed over before
// the boundary.
func TestTheNextCentresSkyForGoodIsAHandoff(t *testing.T) {
	h := torontoCentre(t, alongTheBorder(-86))
	var handed bool
	for _, longitude := range []float64{-85.5, -85.8, -85.95, -86.1} {
		if said := observed(t, h, flying(longitude, 40000, 270)); said != nil && strings.Contains(said.Text, "Minneapolis") {
			handed = true
			break
		}
	}
	assert.True(t, handed)
}
