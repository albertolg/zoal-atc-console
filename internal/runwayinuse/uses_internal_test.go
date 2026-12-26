package runwayinuse

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// atlanta is its easterly flow as apt.dat writes it: jets land on 10 and depart
// from 08R, and nothing else is a jet's.
func atlanta() *navdata.Airport {
	airport := &navdata.Airport{ICAO: "KATL"}
	for _, ends := range [][2]string{{"08L", "26R"}, {"08R", "26L"}, {"09L", "27R"}, {"09R", "27L"}, {"10", "28"}} {
		airport.Surface.Runways = append(airport.Surface.Runways,
			contract.Runway{Ends: []contract.RunwayEnd{{Ident: ends[0]}, {Ident: ends[1]}}})
	}
	airport.Flows = []navdata.Flow{{Name: "Easterly flow", Winds: []navdata.FlowWind{{FromDeg: 0, ToDeg: 180, MaxKts: 100}},
		Runways: []navdata.FlowRule{
			{Runway: "08L", FrequencyHz: 125700000, Operations: []string{"arrivals", "departures"}, Classes: []string{"turboprops", "props", "helos"}},
			{Runway: "09R", FrequencyHz: 125650000, Operations: []string{"arrivals"}, Classes: []string{"heavy"}},
			{Runway: "10", FrequencyHz: 135375000, Operations: []string{"arrivals"}, Classes: []string{"jets"}},
			{Runway: "09L", FrequencyHz: 125650000, Operations: []string{"departures"}, Classes: []string{"heavy"}},
			{Runway: "08R", FrequencyHz: 125700000, Operations: []string{"departures"}, Classes: []string{"jets"}},
		}}}
	return airport
}

// Atlanta's jets land on three runways and depart from two, as the field does,
// and one that planned a runway gets it.
func TestAHubsJetsAreSharedOverTheRunwaysItReallyUses(t *testing.T) {
	airport := atlanta()
	corrected := withUses(airport, preferences["KATL"].Uses)

	landed := map[string]int{}
	for i := range 300 {
		use, picked := pickUse(corrected, "Easterly flow",
			contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: fmt.Sprintf("flight-%d", i)}, "jets", nil, nil)
		require.True(t, picked)
		landed[use.Runway]++
	}
	assert.Len(t, landed, 3)
	for _, runway := range []string{"08L", "09R", "10"} {
		assert.Greater(t, landed[runway], 50, runway)
	}

	for runway, frequency := range map[string]contract.FrequencyHz{"08R": 125700000, "09L": 125650000} {
		use, picked := pickUse(corrected, "Easterly flow",
			contract.RunwayQuery{Operation: contract.RunwayDeparture, Runway: runway}, "jets", nil, nil)
		require.True(t, picked)
		assert.Equal(t, runway, use.Runway)
		assert.Equal(t, frequency, use.FrequencyHz)
	}

	assert.Equal(t, atlanta(), airport, "the shared dataset is not changed")
}

// An end the table does not name keeps its flow's row, and one the flow writes
// twice becomes one use.
func TestUsesCorrectOnlyTheEndsTheyName(t *testing.T) {
	airport := &navdata.Airport{Flows: []navdata.Flow{{Name: "South", Runways: []navdata.FlowRule{
		{Runway: "13R", Operations: []string{"arrivals"}, Classes: []string{"turboprops"}},
		{Runway: "17C", Operations: []string{"arrivals"}, Classes: []string{"jets"}},
		{Runway: "17C", FrequencyHz: 125125000, Operations: []string{"departures"}, Classes: []string{"props"}},
	}}}}
	corrected := withUses(airport, RunwayUses{Arrivals: []string{"17C", "18R"}})
	assert.Equal(t, []navdata.FlowRule{
		{Runway: "13R", Operations: []string{"arrivals"}, Classes: []string{"turboprops"}},
		{Runway: "17C", FrequencyHz: 125125000, Operations: []string{"arrivals"}},
	}, corrected.Flows[0].Runways)
}

// The whole answer, through the table that ships.
func TestAnAtlantaDepartureGetsTheRunwayItPlanned(t *testing.T) {
	f := fields(t, reporting(0, 90, 10), &memoryDecisions{},
		Config{Classes: func(context.Context, string) string { return "jets" }}, atlanta())
	inUse, found, err := f.InUse(t.Context(), "katl", contract.RunwayQuery{Operation: contract.RunwayDeparture, Runway: "09L", AircraftType: "B738"})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "09L", inUse.Runway)
	assert.Equal(t, contract.FrequencyHz(125650000), inUse.DepartureFrequencyHz)
}

func TestAUseThatNamesNoRunwayIsRefused(t *testing.T) {
	_, err := ParsePreferences([]byte("airports:\n  KATL:\n    uses:\n      arrivals: [\"\"]\n    source: x\n"))
	assert.Error(t, err)
	_, err = ParsePreferences([]byte("airports:\n  KATL:\n    uses:\n      arrivals: [\"10\"]\n    source: x\n"))
	assert.NoError(t, err)
}
