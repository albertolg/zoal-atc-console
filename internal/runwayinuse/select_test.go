package runwayinuse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// Ottawa's real runways and its two authored flows, as apt.dat writes them.
func ottawaRunways() []contract.Runway {
	return []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "07"}, {Ident: "25"}}},
		{Ends: []contract.RunwayEnd{{Ident: "14"}, {Ident: "32"}}},
		{Ends: []contract.RunwayEnd{{Ident: "04"}, {Ident: "22"}}},
	}
}

// uses is a flow's runway uses, for both operations.
func uses(runways ...string) []navdata.FlowRule {
	var out []navdata.FlowRule
	for _, runway := range runways {
		out = append(out, navdata.FlowRule{Runway: runway})
	}
	return out
}

func ottawaFlows() []navdata.Flow {
	return []navdata.Flow{
		{Name: "East", WindFromDeg: 25, WindToDeg: 115, WindMaxKts: 99, Runways: uses("07", "04")},
		{Name: "West", WindFromDeg: 205, WindToDeg: 295, WindMaxKts: 99, Runways: uses("25", "22")},
	}
}

func observed(direction, speed int) contract.Observation {
	return contract.Observation{Station: "CYOW", Wind: contract.Wind{
		DirectionDeg: direction, SpeedKts: speed,
	}}
}

// The airport's own configuration knows what the facility actually does.
func TestTheAuthoredFlowWins(t *testing.T) {
	choice, found := runwayinuse.Select(observed(250, 14), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "25", choice.Ident, "250 at 14 is inside the West flow's window")
	assert.Equal(t, "West", choice.Flow)

	choice, found = runwayinuse.Select(observed(70, 10), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "07", choice.Ident)
	assert.Equal(t, "East", choice.Flow)
}

// Ottawa's West flow starts at 205, so a wind just outside it falls through to
// the arithmetic rather than being forced into a configuration it does not fit.
func TestAWindJustOutsideEveryWindowFallsThrough(t *testing.T) {
	choice, found := runwayinuse.Select(observed(200, 14), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow)
	assert.Equal(t, "22", choice.Ident, "22 is the most into a wind from 200")
}

// When the book does not cover the day, the arithmetic does.
func TestWindDecidesWhenNoFlowApplies(t *testing.T) {
	choice, found := runwayinuse.Select(observed(340, 12), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow, "neither window contains 340")
	assert.Equal(t, "32", choice.Ident, "32 is the most into a northerly")
	assert.Greater(t, choice.HeadwindKts, 0.0)
}

// A window can wrap through north, so 350 is inside 300 to 020.
func TestAFlowWindowMayWrapThroughNorth(t *testing.T) {
	flows := []navdata.Flow{{Name: "North", WindFromDeg: 300, WindToDeg: 20, WindMaxKts: 99, Runways: uses("32")}}
	choice, found := runwayinuse.Select(observed(350, 8), true, flows, ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "North", choice.Flow)

	_, matched := runwayinuse.Select(observed(150, 8), true, flows, ottawaRunways(), nil)
	assert.True(t, matched, "still chosen, but on the wind rather than the flow")
}

// A calm wind is the day a field's preferred configuration is for, and the
// first flow it publishes is that configuration.
func TestCalmWindUsesTheFieldsFirstFlow(t *testing.T) {
	calm := contract.Observation{Station: "CYOW", Wind: contract.Wind{Calm: true}}
	choice, found := runwayinuse.Select(calm, true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "East", choice.Flow)
	assert.Equal(t, "07", choice.Ident)
}

// Every runway is into a calm wind, so where no flow is published the choice
// is arbitrary and must be the same one every time: a field that alternates
// ends between turns is worse than one that picks badly.
func TestCalmWindChoosesTheSameEndEveryTime(t *testing.T) {
	calm := contract.Observation{Station: "CYOW", Wind: contract.Wind{Calm: true}}
	first, found := runwayinuse.Select(calm, true, nil, ottawaRunways(), nil)
	require.True(t, found)
	second, _ := runwayinuse.Select(calm, true, nil, ottawaRunways(), nil)
	assert.Equal(t, first.Ident, second.Ident)
	assert.Equal(t, "calm wind, longest runway", first.Reason)
}

// Montreal's flows as apt.dat writes them: 06 first, 24 second, each for
// winds up to fifteen knots, and the strong-wind pair after.
func montrealFlows() []navdata.Flow {
	return []navdata.Flow{
		{Name: "06 Runways", WindFromDeg: 330, WindToDeg: 150, WindMaxKts: 15, Runways: uses("06L", "06R")},
		{Name: "24 Runways", WindFromDeg: 150, WindToDeg: 330, WindMaxKts: 15, Runways: uses("24R", "24L")},
		{Name: "West Runways strong", WindFromDeg: 150, WindToDeg: 330, WindMaxKts: 35, Runways: uses("24R", "24L")},
		{Name: "East Runways strong", WindFromDeg: 330, WindToDeg: 150, WindMaxKts: 35, Runways: uses("06L", "06R")},
	}
}

func montrealRunways() []contract.Runway {
	return []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "06L"}, {Ident: "24R"}}},
		{Ends: []contract.RunwayEnd{{Ident: "06R"}, {Ident: "24L"}}},
		{Ends: []contract.RunwayEnd{{Ident: "10"}, {Ident: "28"}}},
	}
}

// Flown on 25 October: Montreal reported VRB02KT and chose no runway at all,
// so Delivery cleared AC21 without a departure procedure and Departure never
// turned it. A variable wind takes the field's first flow.
func TestAVariableWindUsesTheFieldsFirstFlow(t *testing.T) {
	variable := contract.Observation{Station: "CYUL", Wind: contract.Wind{Variable: true, SpeedKts: 2}}
	choice, found := runwayinuse.Select(variable, true, montrealFlows(), montrealRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "06 Runways", choice.Flow)
	assert.Equal(t, "06L", choice.Ident)
}

// A variable wind past every flow's limit, or at a field with no flows, still
// gets a runway, and the same one every time.
func TestAVariableWindWithNoFlowStillChoosesARunway(t *testing.T) {
	gusty := contract.Observation{Station: "CYUL", Wind: contract.Wind{Variable: true, SpeedKts: 40}}
	first, found := runwayinuse.Select(gusty, true, montrealFlows(), montrealRunways(), nil)
	require.True(t, found)
	assert.Empty(t, first.Flow, "forty knots is past every flow Montreal authored")
	second, _ := runwayinuse.Select(gusty, true, montrealFlows(), montrealRunways(), nil)
	assert.Equal(t, first.Ident, second.Ident)

	light := contract.Observation{Station: "CYOW", Wind: contract.Wind{Variable: true, SpeedKts: 3}}
	_, found = runwayinuse.Select(light, true, nil, ottawaRunways(), nil)
	assert.True(t, found)
}

// A runway chosen from no information is worse than none: the pilot reads it
// back and acts on it.
func TestNoObservationChoosesNothing(t *testing.T) {
	_, found := runwayinuse.Select(contract.Observation{}, false, ottawaFlows(), ottawaRunways(), nil)
	assert.False(t, found)
}

func TestAFlowIsAbandonedAboveItsWindLimit(t *testing.T) {
	flows := []navdata.Flow{{Name: "Light", WindFromDeg: 200, WindToDeg: 250, WindMaxKts: 10, Runways: uses("25")}}
	choice, found := runwayinuse.Select(observed(220, 30), true, flows, ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow, "30 knots is past what this flow is authored for")
	assert.Equal(t, "22", choice.Ident)
}
