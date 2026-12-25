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
		{Name: "East", Winds: []navdata.FlowWind{{FromDeg: 25, ToDeg: 115, MaxKts: 99}}, Runways: uses("07", "04")},
		{Name: "West", Winds: []navdata.FlowWind{{FromDeg: 205, ToDeg: 295, MaxKts: 99}}, Runways: uses("25", "22")},
	}
}

func observed(direction, speed int) contract.Observation {
	return contract.Observation{Station: "CYOW", Wind: contract.Wind{
		DirectionDeg: direction, SpeedKts: speed,
	}}
}

// An authored flow outranks the arithmetic on the wind.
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
// the arithmetic.
func TestAWindJustOutsideEveryWindowFallsThrough(t *testing.T) {
	choice, found := runwayinuse.Select(observed(200, 14), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow)
	assert.Equal(t, "22", choice.Ident, "22 is the most into a wind from 200")
}

// Where no flow covers the wind, the end most into it is chosen.
func TestWindDecidesWhenNoFlowApplies(t *testing.T) {
	choice, found := runwayinuse.Select(observed(340, 12), true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow, "neither window contains 340")
	assert.Equal(t, "32", choice.Ident, "32 is the most into a northerly")
	assert.Greater(t, choice.HeadwindKts, 0.0)
}

// A window can wrap through north, so 350 is inside 300 to 020.
func TestAFlowWindowMayWrapThroughNorth(t *testing.T) {
	flows := []navdata.Flow{{Name: "North", Winds: []navdata.FlowWind{{FromDeg: 300, ToDeg: 20, MaxKts: 99}}, Runways: uses("32")}}
	choice, found := runwayinuse.Select(observed(350, 8), true, flows, ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "North", choice.Flow)

	_, matched := runwayinuse.Select(observed(150, 8), true, flows, ottawaRunways(), nil)
	assert.True(t, matched, "still chosen, but on the wind rather than the flow")
}

// A calm wind takes the first flow a field publishes, its preferred
// configuration.
func TestCalmWindUsesTheFieldsFirstFlow(t *testing.T) {
	calm := contract.Observation{Station: "CYOW", Wind: contract.Wind{Calm: true}}
	choice, found := runwayinuse.Select(calm, true, ottawaFlows(), ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "East", choice.Flow)
	assert.Equal(t, "07", choice.Ident)
}

// Every runway is into a calm wind, so where no flow is published the choice is
// arbitrary and must be the same one every time.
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
		{Name: "06 Runways", Winds: []navdata.FlowWind{{FromDeg: 330, ToDeg: 150, MaxKts: 15}}, Runways: uses("06L", "06R")},
		{Name: "24 Runways", Winds: []navdata.FlowWind{{FromDeg: 150, ToDeg: 330, MaxKts: 15}}, Runways: uses("24R", "24L")},
		{Name: "West Runways strong", Winds: []navdata.FlowWind{{FromDeg: 150, ToDeg: 330, MaxKts: 35}}, Runways: uses("24R", "24L")},
		{Name: "East Runways strong", Winds: []navdata.FlowWind{{FromDeg: 330, ToDeg: 150, MaxKts: 35}}, Runways: uses("06L", "06R")},
	}
}

func montrealRunways() []contract.Runway {
	return []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "06L"}, {Ident: "24R"}}},
		{Ends: []contract.RunwayEnd{{Ident: "06R"}, {Ident: "24L"}}},
		{Ends: []contract.RunwayEnd{{Ident: "10"}, {Ident: "28"}}},
	}
}

// A variable wind has no direction to match a flow's window, and takes the
// field's first flow.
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
	flows := []navdata.Flow{{Name: "Light", Winds: []navdata.FlowWind{{FromDeg: 200, ToDeg: 250, MaxKts: 10}}, Runways: uses("25")}}
	choice, found := runwayinuse.Select(observed(220, 30), true, flows, ottawaRunways(), nil)
	require.True(t, found)
	assert.Empty(t, choice.Flow, "30 knots is past what this flow is authored for")
	assert.Equal(t, "22", choice.Ident)
}

// Los Angeles writes its westerly flow with two wind rules: any wind to four
// knots, or its own side of the compass. Only the last was read, and a light
// easterly wind turned the field round.
func TestAFlowIsUsedInAnyOfItsWinds(t *testing.T) {
	flows := []navdata.Flow{
		{Name: "Westerly", Winds: []navdata.FlowWind{{FromDeg: 0, ToDeg: 359, MaxKts: 4}, {FromDeg: 161, ToDeg: 339, MaxKts: 99}}, Runways: uses("25")},
		{Name: "Easterly", Winds: []navdata.FlowWind{{FromDeg: 340, ToDeg: 160, MaxKts: 99}}, Runways: uses("07")},
	}
	for _, tc := range []struct {
		direction, speed int
		flow             string
	}{{100, 4, "Westerly"}, {100, 5, "Easterly"}, {250, 12, "Westerly"}} {
		choice, found := runwayinuse.Select(observed(tc.direction, tc.speed), true, flows, ottawaRunways(), nil)
		require.True(t, found)
		assert.Equal(t, tc.flow, choice.Flow, "%03d at %d", tc.direction, tc.speed)
	}
}

// Two hundred flows write every direction as 000 to 360, which read as north
// alone.
func TestAWindRuleRoundTheCompassAdmitsEveryDirection(t *testing.T) {
	flows := []navdata.Flow{{Name: "Light", Winds: []navdata.FlowWind{{FromDeg: 0, ToDeg: 360, MaxKts: 10}}, Runways: uses("07")}}
	choice, found := runwayinuse.Select(observed(250, 8), true, flows, ottawaRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "Light", choice.Flow)
}
