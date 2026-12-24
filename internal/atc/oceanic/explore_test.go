//go:build explore

package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/test/exploration"
)

// Every state a crossing can reach by button with no model, from Gander's
// area into Shanwick's, and whether it can still reach Shanwick from each.
func TestAnOceanicCrossingHasNoDeadEnds(t *testing.T) {
	report, err := exploration.Run(context.Background(), crossing("west", false))
	require.NoError(t, err)
	t.Log(report.String())
	require.True(t, report.Complete, "the space was not covered")
	require.Empty(t, report.Failures)
	require.NotZero(t, report.Goals)
	require.Empty(t, report.DeadEnds)
}

// An aircraft that appears mid-track with nobody having handed it over — an
// AI flight caught at the edge of the bubble, or a real pilot who started
// aloft — and flies only what a normal pilot presses: its first call is the
// position report Gander expects of an aircraft it has never heard from.
func TestANormalPilotCalledColdOnOceanicHasNoDeadEnds(t *testing.T) {
	report, err := exploration.Run(context.Background(), crossing("mid", true))
	require.NoError(t, err)
	t.Log(report.String())
	require.True(t, report.Complete, "the space was not covered")
	require.NotZero(t, report.Goals)
	require.Empty(t, report.DeadEnds)
}

// The crossing flown by the console's own pilot, with the session ended from
// every state on the way: the AI aircraft left behind when the real pilots
// fly away from it. Nothing may speak to it afterwards or wait on it.
func TestAnOceanicCrossingLeftBehindLeavesNothingWaiting(t *testing.T) {
	console := crossing("west", true)
	console.Ending = true
	report, err := exploration.Run(context.Background(), console)
	require.NoError(t, err)
	t.Log(report.String())
	require.True(t, report.Complete, "the space was not covered")
	for _, left := range report.Leftovers {
		t.Errorf("%s (from %d states), first by: %v", left.What, left.Count, left.Trace)
	}
}

// crossing is the crossing from Gander's area into Shanwick's, from a place
// along it.
func crossing(start string, normal bool) exploration.Console {
	plan := contract.FlightPlan{CruiseAltitudeFt: 35000, Fixes: []contract.Fix{
		{Ident: "AHEAD", LatitudeDeg: 51, LongitudeDeg: -40},
		{Ident: "BEYOND", LatitudeDeg: 51, LongitudeDeg: -20},
	}}
	east := func(longitude float64) contract.WorldView {
		world := overWater(longitude, 35000)
		world.Ownship.AircraftType = "B77W"
		return world
	}
	return exploration.Console{
		Build: func(shared *exploration.Shared) []contract.Module {
			return []contract.Module{oceanic.New(oceanic.Dependencies{
				Model: &contract.AbsentModel{}, Airspace: areas(), Strips: shared.Strips(),
				Exchanges: shared.Exchanges(),
				Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
					return plan, true, nil
				}),
			})}
		},
		Positions: []contract.StationView{
			{ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic", Role: contract.RoleOceanic, FrequencyHz: gander},
			{ID: "EGGX_OCEANIC", Facility: "EGGX", Name: "Shanwick Oceanic", Role: contract.RoleOceanic, FrequencyHz: shanwick},
		},
		Flight: contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		Tuned:  "CZQX_OCEANIC",
		Start:  start,
		Normal: normal,
		Places: map[string]exploration.Place{
			"west":     {World: east(-45), Next: []exploration.Move{{To: "mid"}}},
			"mid":      {World: east(-35), Next: []exploration.Move{{To: "boundary"}}},
			"boundary": {World: east(-29), Next: []exploration.Move{{To: "east"}}},
			"east":     {World: east(-22)},
		},
		Flags: []exploration.Flag{
			{Name: "shanwick", Station: "EGGX_OCEANIC"},
		},
		Skip:      []string{"radio_check"},
		Counts:    []string{"reports"},
		Options:   2,
		Failures:  !normal,
		MaxStates: 200000,
		Goal: func(v exploration.View) bool {
			return v.Tuned == "EGGX_OCEANIC" && v.Flags["shanwick"]
		},
	}
}
