package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// turnedTo07 is Ottawa Tower with the field turned round to 07, as a new
// METAR turns it, while a departure is already at the hold line for 25.
func turnedTo07(t *testing.T, slots map[string]string) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: judging("departure_request", 0.95, slots), Surfaces: surfaces(), Runways: newAuthority(),
		Stations: stations(), Weather: reporting(observedAt, contract.Wind{DirectionDeg: 70, SpeedKts: 8}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "07"}, true, nil
		}),
	})
}

// A departure already at the 25 hold line when the field turns to 07 departs
// from where it is, with the wind said (#1230). Naming no runway, it was
// cleared on "runway zero seven", the far end.
func TestADepartureAtTheOldEndDepartsFromWhereItIs(t *testing.T) {
	for name, slots := range map[string]map[string]string{"named": {"runway": "25"}, "unnamed": nil} {
		t.Run(name, func(t *testing.T) {
			h := turnedTo07(t, slots)
			h.World(at("holdshort25", true))
			result, err := h.Pilot(context.Background(), "ready for departure")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, runway two five, wind zero seven zero at eight, cleared for takeoff.", result.Transmission.Text)
		})
	}
}

// With arrivals already on final to the new end, it is held short: they are
// coming straight at it.
func TestADepartureAtTheOldEndIsHeldForArrivalsToTheNewOne(t *testing.T) {
	for name, slots := range map[string]map[string]string{"named": {"runway": "25"}, "unnamed": nil} {
		t.Run(name, func(t *testing.T) {
			h := turnedTo07(t, slots)
			h.World(onFinalTo07(at("holdshort25", true), 6*1852))
			result, err := h.Pilot(context.Background(), "ready for departure")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, hold short of runway two five, traffic six mile final.", result.Transmission.Text)
		})
	}
}

// At the end in use, nothing is different.
func TestADepartureAtTheEndInUseIsClearedOnIt(t *testing.T) {
	h := turnedTo07(t, nil)
	h.World(at("holdshort07", true))
	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway zero seven")
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}
