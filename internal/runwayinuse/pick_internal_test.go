package runwayinuse

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Montreal's 06 flow lands 06L and departs 06R on 124.65, and its 24 flow
// departs 24L on 120.425. The departure frequency is the flow's departure
// one whichever end of it the console chose.
func TestTheFlowsDepartureFrequencyIsTheRunwaysDepartureFrequency(t *testing.T) {
	flows := []navdata.Flow{
		{Name: "06 Runways", Runways: []navdata.FlowRule{
			{Runway: "06L", FrequencyHz: 124650000, Operations: []string{"arrivals"}},
			{Runway: "06R", FrequencyHz: 124650000, Operations: []string{"departures"}},
		}},
		{Name: "24 Runways", Runways: []navdata.FlowRule{
			{Runway: "24R", FrequencyHz: 120425000, Operations: []string{"arrivals"}},
			{Runway: "24L", FrequencyHz: 120425000, Operations: []string{"departures"}},
		}},
	}
	assert.Equal(t, contract.FrequencyHz(124650000), departureFrequency(flows, "06 Runways", "06L"))
	assert.Equal(t, contract.FrequencyHz(120425000), departureFrequency(flows, "24 Runways", "24R"))
	assert.Zero(t, departureFrequency(flows, "", "06L"), "no flow chosen, nothing published")
	assert.Zero(t, departureFrequency(flows, "West Runways strong", "24L"), "a flow the field does not have")
}

// Toronto as the field publishes it: its runway ends and its north-east flow,
// 05 for both, 06L departures and 06R arrivals.
func toronto() *navdata.Airport {
	end := func(ident string, lat, lon float64) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: lat, LongitudeDeg: lon}
	}
	airport := &navdata.Airport{ICAO: "CYYZ"}
	airport.Surface.Runways = []contract.Runway{
		{Ends: []contract.RunwayEnd{end("05", 43.6741405, -79.6640579), end("23", 43.6951488, -79.633594)}},
		{Ends: []contract.RunwayEnd{end("06L", 43.6610613, -79.6234339), end("24R", 43.6793572, -79.5968261)}},
		{Ends: []contract.RunwayEnd{end("06R", 43.658306, -79.6219403), end("24L", 43.6753011, -79.5972309)}},
	}
	all := []string{"heavy", "jets", "turboprops", "props", "helos", "fighters"}
	airport.Flows = []navdata.Flow{{Name: "NE Flow", Runways: []navdata.FlowRule{
		{Runway: "05", FrequencyHz: 128800000, Operations: []string{"arrivals", "departures"}, Classes: all},
		{Runway: "06L", FrequencyHz: 127575000, Operations: []string{"departures"}, Classes: all},
		{Runway: "06R", Operations: []string{"arrivals"}, Classes: all},
	}}}
	return airport
}

// A departure is given the runway nearest where it is: off Ramp H on the east
// side that is 06L, and off the general aviation apron in the north-west it is
// 05.
func TestADepartureIsGivenTheNearestRunwayTheFlowDepartsFrom(t *testing.T) {
	airport := toronto()
	rampH := geo.At(43.682352, -79.599087)
	use, picked := pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH}, "jets", nil, nil)
	require.True(t, picked)
	assert.Equal(t, "06L", use.Runway)
	assert.Equal(t, contract.FrequencyHz(127575000), use.FrequencyHz, "and the departure frequency that use publishes")

	northWest := geo.At(43.689029, -79.651636)
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &northWest}, "jets", nil, nil)
	assert.Equal(t, "05", use.Runway)

	// Never the arrival runway, however near.
	besideArrivals := geo.At(43.6575, -79.6230)
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &besideArrivals}, "", nil, nil)
	assert.NotEqual(t, "06R", use.Runway)
}

// Arrivals are spread across the runways the flow lands on, each aircraft
// kept on one by its flight ID however it moves, so Center, Approach and Tower
// all name the same runway for it.
func TestArrivalsAreSpreadAndEachKeepsItsRunway(t *testing.T) {
	airport := toronto()
	seen := map[string]bool{}
	for i := range 20 {
		id := fmt.Sprintf("flight-%d", i)
		here, far := geo.At(43.5, -79.9), geo.At(44.5, -78.0)
		a, _ := pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: id, Position: &here}, "jets", nil, nil)
		b, _ := pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: id, Position: &far}, "jets", nil, nil)
		assert.Equal(t, a.Runway, b.Runway, "one aircraft, one runway, wherever it is")
		assert.Contains(t, []string{"05", "06R"}, a.Runway)
		seen[a.Runway] = true
	}
	assert.Len(t, seen, 2, "both landing runways are used")
}

// A use published for some classes of aircraft only is never given to
// another, and a procedure narrows to the runways it serves; neither empties
// the choice.
func TestTheClassAndProcedureNarrowTheChoice(t *testing.T) {
	airport := toronto()
	airport.Flows[0].Runways[1].Classes = []string{"props", "turboprops"}
	rampH := geo.At(43.682352, -79.599087)
	use, _ := pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH}, "heavy", nil, nil)
	assert.Equal(t, "05", use.Runway, "06L is published for props and turboprops only")
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH}, "props", nil, nil)
	assert.Equal(t, "06L", use.Runway)
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH}, "fighters", nil, nil)
	assert.Equal(t, "05", use.Runway, "fighters are published on 05 only here, so it narrows to 05")

	airport = toronto()
	airport.Procedures = []contract.Procedure{{Kind: contract.ProcedureSID, Ident: "DEDKI5", Runways: []string{"05"}}}
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH, Procedure: "DEDKI5"}, "", nil, nil)
	assert.Equal(t, "05", use.Runway, "the SID is published off 05 only")
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH, Procedure: "NOSUCH"}, "", nil, nil)
	assert.Equal(t, "06L", use.Runway, "a procedure the field does not publish narrows nothing")
}

// A question about the field rather than an aircraft, or a runway not chosen
// from a flow, is the field's one answer.
func TestTheFieldsOwnQuestionIsNotAnAircrafts(t *testing.T) {
	airport := toronto()
	_, picked := pickUse(airport, "NE Flow", contract.RunwayQuery{}, "", nil, nil)
	assert.False(t, picked)
	_, picked = pickUse(airport, "", contract.RunwayQuery{Operation: contract.RunwayArrival, FlightID: "x"}, "", nil, nil)
	assert.False(t, picked)
}

// A runway the aircraft planned is its runway where the flow uses it for what
// it is doing, however near another is; a planned runway the flow does not use
// for that narrows nothing. Toronto departing 05 and 06L keeps a departure
// planned off 06L on 06L from a stand nearest 05.
func TestThePlannedRunwayIsGivenWhereTheFlowUsesIt(t *testing.T) {
	airport := toronto()
	northWest := geo.At(43.689029, -79.651636)
	use, _ := pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &northWest, Runway: "06L"}, "jets", nil, nil)
	assert.Equal(t, "06L", use.Runway)
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &northWest, Runway: "6L"}, "jets", nil, nil)
	assert.Equal(t, "06L", use.Runway, "written without its zero")
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &northWest, Runway: "24R"}, "jets", nil, nil)
	assert.Equal(t, "05", use.Runway, "24R is not in use: the nearest, as for a plan with no runway")
	use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &northWest, Runway: "06R"}, "jets", nil, nil)
	assert.Equal(t, "05", use.Runway, "06R is in use for arrivals only")

	for i := range 20 {
		use, _ = pickUse(airport, "NE Flow", contract.RunwayQuery{Operation: contract.RunwayArrival,
			FlightID: fmt.Sprintf("flight-%d", i), Runway: "06R"}, "jets", nil, nil)
		assert.Equal(t, "06R", use.Runway, "every arrival planned onto 06R lands 06R")
	}
}

// A plan made on an older cycle names the runway by the number it had.
func TestAPlanNamingARunwaysOldNumberIsThatRunway(t *testing.T) {
	airport := toronto()
	airport.Surface.Runways[0].Ends[0].Former = "04"
	rampH := geo.At(43.682352, -79.599087)
	use, picked := pickUse(airport, "NE Flow", contract.RunwayQuery{
		Operation: contract.RunwayDeparture, Position: &rampH, Runway: "04"}, "jets", nil, nil)
	require.True(t, picked)
	assert.Equal(t, "05", use.Runway)
}

// The ends a flow lands on are named to every arrival, once each, and never one it only
// departs from.
func TestTheEndsAFlowLandsOnAreNamed(t *testing.T) {
	assert.ElementsMatch(t, []string{"05", "06R"}, landedOn(toronto(), "NE Flow"))
	assert.Empty(t, landedOn(toronto(), ""))
}
