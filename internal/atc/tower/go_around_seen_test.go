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

// An arrival told to continue can go around without saying so. Seen over the
// runway too high to be landing, it is told what to fly and sent to Approach,
// without a "roger", and nothing clears it to land afterwards.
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

// The question that sends a go-around to Approach says it is one and whose,
// whether Tower sees it or the pilot reports it.
func TestAGoAroundAsksForThePositionThatWorkedTheFlight(t *testing.T) {
	ctx := context.Background()
	for name, goAround := range map[string]func(*scenario.Harness) error{
		"seen": func(h *scenario.Harness) error {
			_, err := h.World(over(900, 600)).WorldChanged(ctx, contract.WorldPositionReport, "")
			return err
		},
		"reported": func(h *scenario.Harness) error {
			_, err := h.World(at("shortfinal25", false)).Pilot(ctx, "going around")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []contract.SectorQuery
			h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
				Model: &speaking{turns: []judgementStub{
					{Intent: "inbound_report", Confidence: 0.95, Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"}},
					{Intent: "going_around", Confidence: 0.95},
				}},
				Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
				Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
				Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
					return contract.Airport{ICAO: "CYOW", ElevationFt: ottawaElevationFt}, strings.EqualFold(icao, "CYOW"), nil
				}),
				Sectors: contract.SectorsFunc(func(_ context.Context, query contract.SectorQuery) (contract.StationView, bool, error) {
					if query.Role == contract.RoleApproach {
						asked = append(asked, query)
					}
					return contract.StationView{}, false, nil
				}),
			})
			_, err := h.World(at("fivemile25", false)).Pilot(ctx, "five mile final runway two five")
			require.NoError(t, err)
			require.Empty(t, asked)

			require.NoError(t, goAround(h))
			require.Len(t, asked, 1)
			assert.True(t, asked[0].GoAround)
			assert.NotEmpty(t, asked[0].Flight)
		})
	}
}
