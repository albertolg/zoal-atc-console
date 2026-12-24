package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// montrealThenToronto is the line ACA181 was handed across: Montreal east of
// 76.2 west, a low sector under its own sky, and Toronto west of it.
func montrealThenToronto(_ context.Context, _, longitude, altitudeFt float64) (contract.StationView, bool, error) {
	switch {
	case longitude < -76.2:
		return highCentre, true, nil
	case altitudeFt < 18000:
		return contract.StationView{ID: "CZUL_CTR_134675", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: 134_675_000}, true, nil
	}
	return contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: 132_850_000}, true, nil
}

func handedToToronto(t *testing.T, altitudeFt int) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: contract.AirspaceFunc(montrealThenToronto), Strips: departing(12000, 36000),
	}))
	require.NoError(t, err)
	h.Station(highCentre)
	h.Tune(highCentre.FrequencyHz).World(flying(-76.122, 12554, 260))
	_, err = h.Coordination(context.Background(), handedBy("CZUL_CTR_134675", map[string]any{
		"callsign": "TEST123", "altitudeFt": altitudeFt,
	}))
	require.NoError(t, err)
	return h
}

// Out of Ottawa on 7 December Montreal cleared ACA181 to FL360 and handed it to
// Toronto before the boundary. Toronto answered the check-in "climb and
// maintain one six thousand, expect higher from Montreal Center", the centre
// the aircraft was leaving (C100).
func TestACentreHandedAnAircraftEarlyGivesTheClimbItself(t *testing.T) {
	h := handedToToronto(t, 36000)

	result, err := h.Pilot(context.Background(), "Toronto, test one two three, one two thousand six hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.NotContains(t, result.Transmission.Text, "expect higher")
	assert.NotContains(t, result.Transmission.Text, "one six thousand")
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 36000, centerState(t, h).Assigned.AltitudeFt)
}
