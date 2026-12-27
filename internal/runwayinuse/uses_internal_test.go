package runwayinuse

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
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

// miami is two of its flows as apt.dat writes them, on its published thresholds:
// 12 departs in the east flow and nothing lands on it.
func miami() *navdata.Airport {
	airport := &navdata.Airport{ICAO: "KMIA", LatitudeDeg: 25.7954, LongitudeDeg: -80.2901}
	end := func(ident string, latitude, longitude float64) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	airport.Surface.Runways = []contract.Runway{
		{Ends: []contract.RunwayEnd{end("08L", 25.8028970, -80.3015440), end("26R", 25.8039810, -80.2754310)}},
		{Ends: []contract.RunwayEnd{end("08R", 25.8007005, -80.3014304), end("26L", 25.8020175, -80.2695354)}},
		{Ends: []contract.RunwayEnd{end("09", 25.7860992, -80.3148475), end("27", 25.7877310, -80.2753500)}},
		{Ends: []contract.RunwayEnd{end("12", 25.7992860, -80.3022920), end("30", 25.7866250, -80.2775390)}},
	}
	rule := func(runway, operation string) navdata.FlowRule {
		return navdata.FlowRule{Runway: runway, Operations: []string{operation},
			Classes: []string{"heavy", "jets", "turboprops", "props", "helos"}}
	}
	airport.Flows = []navdata.Flow{
		{Name: "East W/12 VFR ATC Flow", Winds: []navdata.FlowWind{{FromDeg: 30, ToDeg: 179, MaxKts: 35}}, Runways: []navdata.FlowRule{
			rule("09", "arrivals"), rule("08L", "arrivals"), rule("08R", "departures"), rule("12", "departures")}},
		{Name: "East VFR ATC Flow", Winds: []navdata.FlowWind{{FromDeg: 0, ToDeg: 179, MaxKts: 75}}, Runways: []navdata.FlowRule{
			rule("09", "arrivals"), rule("08L", "arrivals"), rule("08R", "departures")}},
	}
	return airport
}

// Miami lands on 12 and 09 and departs from the 08s in the flow that uses 12. Its
// other east flow, which has no 12, lands where it did.
func TestMiamiLandsOnTheRunwayItsFlowOnlyDeparts(t *testing.T) {
	used := func(wind int, query contract.RunwayQuery) map[string]int {
		f := fields(t, reporting(0, wind, 10), &memoryDecisions{},
			Config{Classes: func(context.Context, string) string { return "jets" }}, miami())
		runways := map[string]int{}
		for i := range 300 {
			query.FlightID, query.AircraftType = fmt.Sprintf("flight-%d", i), "B738"
			inUse, found, err := f.InUse(t.Context(), "KMIA", query)
			require.NoError(t, err)
			require.True(t, found)
			runways[inUse.Runway]++
		}
		return runways
	}
	landed := used(80, contract.RunwayQuery{Operation: contract.RunwayArrival})
	assert.Len(t, landed, 2)
	assert.Greater(t, landed["09"], 100)
	assert.Greater(t, landed["12"], 100)
	assert.Equal(t, map[string]int{"08L": 300}, used(80, contract.RunwayQuery{Operation: contract.RunwayDeparture, Runway: "08L"}))
	assert.Equal(t, map[string]int{"08R": 300}, used(80, contract.RunwayQuery{Operation: contract.RunwayDeparture, Runway: "08R"}))

	landed = used(10, contract.RunwayQuery{Operation: contract.RunwayArrival})
	assert.Len(t, landed, 2)
	assert.Positive(t, landed["08L"])
	assert.Zero(t, landed["12"])
}

// Arrivals to converging runways land on their own side, so that those from the
// north and from the south do not cross in front of the field.
func TestArrivalsToConvergingRunwaysLandOnTheirOwnSide(t *testing.T) {
	airport := withUses(miami(), preferences["KMIA"].Uses)
	east := contract.RunwayQuery{Operation: contract.RunwayArrival}
	from := func(latitude, longitude float64) func() (geo.Point, bool) {
		return func() (geo.Point, bool) { return geo.At(latitude, longitude), true }
	}
	west := miami()
	west.Flows = []navdata.Flow{{Name: "West", Runways: []navdata.FlowRule{
		{Runway: "26R", Operations: []string{"arrivals"}}, {Runway: "30", Operations: []string{"arrivals"}}}}}
	for i := range 100 {
		east.FlightID = fmt.Sprintf("flight-%d", i)
		for _, c := range []struct {
			airport *navdata.Airport
			flow    string
			from    func() (geo.Point, bool)
			want    string
		}{
			{airport, "East W/12 VFR ATC Flow", from(28.4, -81.3), "12"},
			{airport, "East W/12 VFR ATC Flow", from(23.1, -81.0), "09"},
			{west, "West", from(28.4, -81.3), "26R"},
			{west, "West", from(23.1, -81.0), "30"},
		} {
			use, picked := pickUse(c.airport, c.flow, east, "jets", nil, c.from)
			require.True(t, picked)
			assert.Equal(t, c.want, use.Runway, c.flow)
		}
	}
}
