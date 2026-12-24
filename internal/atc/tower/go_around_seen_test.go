package tower_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ottawaKnowingTheField is Ottawa with the field's elevation, which a
// height over the threshold needs.
func ottawaKnowingTheField(t *testing.T) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"},
	}}}
	return working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(),
		Stations: stations(), Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", ElevationFt: ottawaElevationFt}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
}

// over is the arrival this far past the threshold of 25, this high above
// the field.
func over(meters, heightFt float64) contract.WorldView {
	point := alongRunway25(meters)
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: point[0], LongitudeDeg: point[1], AltitudeFtMSL: ottawaElevationFt + heightFt,
		HeadingDeg: course25, GroundspeedKts: 150,
	}}
}

// An AI arrival told to continue behind traffic goes around on its own at two
// hundred feet with no landing clearance, and says nothing. Tower, still
// holding it as continuing, cleared it to land as it climbed away and never
// handed it to Approach. Seen over the runway too high to be landing, it is
// told what to fly and sent to Approach, without a "roger" for a call nobody
// made, and nothing clears it to land afterwards.
func TestAContinuingArrivalSeenGoingAroundIsSentToApproach(t *testing.T) {
	ctx := context.Background()
	h := ottawaKnowingTheField(t)
	behind := flying(at("fivemile25", false), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25"))
	_, err := h.World(behind).Pilot(ctx, "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Continuing)

	seen, err := h.World(over(600, 700)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, seen.Transmission, "an aircraft going around is told where to go")
	assert.True(t, strings.HasPrefix(seen.Transmission.Text, "TEST123, fly runway heading, contact Approach"),
		seen.Transmission.Text)
	state := towerState(t, h)
	assert.Nil(t, state.Continuing)
	assert.Equal(t, string(contract.RoleApproach), state.HandedTo)

	again, err := h.World(over(2500, 1500)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "cleared to land")
	}
}

// The same with a landing clearance standing: the pilot went around without
// calling, and the runway goes back with the clearance.
func TestAClearedArrivalSeenGoingAroundGivesTheRunwayBack(t *testing.T) {
	ctx := context.Background()
	h := ottawaKnowingTheField(t)
	_, err := h.World(at("fivemile25", false)).Pilot(ctx, "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)

	seen, err := h.World(over(900, 600)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, seen.Transmission)
	assert.Contains(t, seen.Transmission.Text, "contact Approach")
	state := towerState(t, h)
	assert.Nil(t, state.Clearance)
	assert.Empty(t, state.HoldsPavement, "the runway is given back")
}

// An arrival landing is not going around: low over the threshold, or high
// still short of it.
func TestALandingIsNotAGoAround(t *testing.T) {
	ctx := context.Background()
	for name, view := range map[string]contract.WorldView{
		"flaring over the threshold": over(300, 30),
		"high on final":              over(-1500, 600),
	} {
		t.Run(name, func(t *testing.T) {
			h := ottawaKnowingTheField(t)
			_, err := h.World(at("fivemile25", false)).Pilot(ctx, "five mile final runway two five")
			require.NoError(t, err)
			result, err := h.World(view).WorldChanged(ctx, contract.WorldPositionReport, "")
			require.NoError(t, err)
			if result.Transmission != nil {
				assert.NotContains(t, result.Transmission.Text, "contact Approach")
			}
			assert.NotNil(t, towerState(t, h).Clearance, "still cleared to land")
		})
	}
}
