package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// levelUnknown is an aircraft in radar contact that nobody cleared to a level and that
// named none, off a field whose terminal area has a floor of a thousand feet from four
// miles out to its edge at fifteen, and the centre under the floor.
func levelUnknown(t *testing.T) *scenario.Harness {
	t.Helper()
	h := working(t, departure.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}), Airports: airports(),
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			miles := milesFrom(cyow.LatitudeDeg, cyow.LongitudeDeg, latitude, longitude)
			if altitudeFt <= 7000 && (miles <= 4 || (miles <= 15 && altitudeFt >= 1000)) {
				return contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Name: "OTTAWA DEPARTURE",
					Role: contract.RoleDeparture, FrequencyHz: departureChannel}, true, nil
			}
			return contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
	})
	h.World(out(2, 45, 400))
	_, err := h.Pilot(context.Background(), "departure, test one two three, with you")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	return h
}

// FFT2676 was handed to Miami Oceanic at 507 feet, four seconds after "radar contact",
// because held at that height it would have been under the floor a minute later. A rate
// of climb that is zero, or not steady yet, makes no difference.
func TestAnAircraftJustOffTheRunwayWithNoKnownLevelIsKept(t *testing.T) {
	for _, fpm := range []float64{2000, 275, 0, -150} {
		h := levelUnknown(t)
		view := out(2.5, 45, 507)
		view.Ownship.VerticalSpeedFpm = fpm
		assert.NotContains(t, reported(t, h, view), "contact Montreal", "at %v feet a minute", fpm)
		assert.Empty(t, departureState(t, h).HandedTo)
	}
}

// It is handed on all the same: under the floor once it is there, through the top once
// it is through, and at the edge a minute before it.
func TestAnAircraftWithNoKnownLevelIsHandedOnWhereverItLeaves(t *testing.T) {
	for name, view := range map[string]contract.WorldView{
		"under the floor":   out(5, 45, 700),
		"through the top":   out(8, 45, 7100),
		"ahead of the edge": out(12.5, 45, 4000),
	} {
		t.Run(name, func(t *testing.T) {
			h := levelUnknown(t)
			require.NotContains(t, reported(t, h, out(2.5, 45, 507)), "contact Montreal")
			assert.Contains(t, reported(t, h, view), "contact Montreal")
			assert.Equal(t, "center", departureState(t, h).HandedTo)
		})
	}
}
