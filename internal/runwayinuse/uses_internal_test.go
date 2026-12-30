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

// westerly is one flow of a field as apt.dat writes it.
func westerly(icao string, rules ...navdata.FlowRule) *navdata.Airport {
	airport := &navdata.Airport{ICAO: icao, Flows: []navdata.Flow{{Name: "Westerly flow", Runways: rules}}}
	for _, rule := range rules {
		airport.Surface.Runways = append(airport.Surface.Runways,
			contract.Runway{Ends: []contract.RunwayEnd{{Ident: rule.Runway}}})
	}
	return airport
}

// jetsMay is the runway ends of the westerly flow left to a jet.
func jetsMay(airport *navdata.Airport, operation contract.RunwayOperation) []string {
	var ends []string
	for _, rule := range usesFor(airport, "Westerly flow", contract.RunwayQuery{Operation: operation}, "jets", nil) {
		ends = append(ends, rule.Runway)
	}
	return ends
}

// Los Angeles lands on the outer runway of each pair and departs from the inner
// one. apt.dat gives a jet 24R and 24L alone.
func TestLosAngelesUsesBothPairs(t *testing.T) {
	others := []string{"jets", "turboprops", "props", "helos", "fighters"}
	airport := westerly("KLAX",
		navdata.FlowRule{Runway: "24R", Operations: []string{"arrivals"}, Classes: others},
		navdata.FlowRule{Runway: "24L", Operations: []string{"departures"}, Classes: others},
		navdata.FlowRule{Runway: "25R", Operations: []string{"departures"}, Classes: []string{"heavy"}},
		navdata.FlowRule{Runway: "25L", Operations: []string{"arrivals"}, Classes: []string{"heavy"}},
	)
	assert.Equal(t, []string{"24R"}, jetsMay(airport, contract.RunwayArrival), "as apt.dat writes it")

	corrected := withUses(airport, preferences["KLAX"].Uses)
	assert.Equal(t, []string{"24R", "25L"}, jetsMay(corrected, contract.RunwayArrival))
	assert.Equal(t, []string{"24L", "25R"}, jetsMay(corrected, contract.RunwayDeparture))
}

// Phoenix lands on 25L and 26 and departs from 25R. apt.dat lands a jet on 25R
// and names nothing for it to depart from, so it was given the runways the
// propeller aircraft use.
func TestPhoenixJetsDepartFromTheRunwayBetween(t *testing.T) {
	small := []string{"turboprops", "props"}
	airport := westerly("KPHX",
		navdata.FlowRule{Runway: "26", Operations: []string{"arrivals", "departures"}, Classes: small},
		navdata.FlowRule{Runway: "25R", Operations: []string{"arrivals"}, Classes: []string{"heavy", "jets", "fighters"}},
		navdata.FlowRule{Runway: "25L", Operations: []string{"arrivals", "departures"}, Classes: []string{"turboprops", "props", "helos"}},
	)
	assert.Equal(t, []string{"25R"}, jetsMay(airport, contract.RunwayArrival), "as apt.dat writes it")
	assert.Equal(t, []string{"26", "25L"}, jetsMay(airport, contract.RunwayDeparture), "as apt.dat writes it")

	corrected := withUses(airport, preferences["KPHX"].Uses)
	assert.Equal(t, []string{"26", "25L"}, jetsMay(corrected, contract.RunwayArrival))
	assert.Equal(t, []string{"25R"}, jetsMay(corrected, contract.RunwayDeparture))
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

// miami is its runways on their published thresholds, landing west on 26R and 30.
func miami() *navdata.Airport {
	airport := &navdata.Airport{ICAO: "KMIA", LatitudeDeg: 25.7954, LongitudeDeg: -80.2901}
	end := func(ident string, latitude, longitude float64) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	airport.Surface.Runways = []contract.Runway{
		{Ends: []contract.RunwayEnd{end("08L", 25.8028970, -80.3015440), end("26R", 25.8039810, -80.2754310)}},
		{Ends: []contract.RunwayEnd{end("12", 25.7992860, -80.3022920), end("30", 25.7866250, -80.2775390)}},
	}
	airport.Flows = []navdata.Flow{{Name: "West", Runways: []navdata.FlowRule{
		{Runway: "30", Operations: []string{"arrivals"}}, {Runway: "26R", Operations: []string{"arrivals"}}}}}
	return airport
}

// Arrivals to converging runways land on their own side, so that those from the
// north and from the south do not cross in front of the field.
func TestArrivalsToConvergingRunwaysLandOnTheirOwnSide(t *testing.T) {
	for want, latitude := range map[string]float64{"26R": 28.4, "30": 23.1} {
		for i := range 100 {
			use, picked := pickUse(miami(), "West",
				contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: fmt.Sprintf("flight-%d", i)}, "jets", nil,
				func() (geo.Point, bool) { return geo.At(latitude, -81.0), true })
			require.True(t, picked)
			assert.Equal(t, want, use.Runway)
		}
	}
}

// What a broadcast names is the runways jets use, not the ones only light aircraft get.
func TestTheFieldsRunwaysAreTheOnesJetsUse(t *testing.T) {
	airport := atlanta()
	assert.Equal(t, []string{"10"}, namedFor(airport, "Easterly flow", contract.RunwayArrival))
	assert.Equal(t, []string{"08R"}, namedFor(airport, "Easterly flow", contract.RunwayDeparture))
	assert.Empty(t, namedFor(airport, "", contract.RunwayArrival), "no authored flow applied")
}
