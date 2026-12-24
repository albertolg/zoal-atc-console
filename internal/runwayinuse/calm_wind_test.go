package runwayinuse_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// Moose Jaw's three runways as X-Plane's global apt.dat draws them, and no
// authored flows: 03/21 is about a kilometre, 11R/29L 2.2 km and 11L/29R
// 2.6 km, and only the 11s and 29s have instrument approaches.
func mooseJawRunways() []contract.Runway {
	return []contract.Runway{
		{Ends: []contract.RunwayEnd{
			{Ident: "03", LatitudeDeg: 50.3263839, LongitudeDeg: -105.5588295},
			{Ident: "21", LatitudeDeg: 50.3333313, LongitudeDeg: -105.5488980},
		}},
		{Ends: []contract.RunwayEnd{
			{Ident: "11R", LatitudeDeg: 50.3322592, LongitudeDeg: -105.5745421},
			{Ident: "29L", LatitudeDeg: 50.3226484, LongitudeDeg: -105.5471596},
		}},
		{Ends: []contract.RunwayEnd{
			{Ident: "11L", LatitudeDeg: 50.3380975, LongitudeDeg: -105.5750505},
			{Ident: "29R", LatitudeDeg: 50.3269342, LongitudeDeg: -105.5433447},
		}},
	}
}

func mooseJaw(wind contract.Wind) contract.Observation {
	return contract.Observation{Station: "CYMJ", Wind: wind}
}

// In a calm the field's calm wind runway is used (FAA JO 7110.65 3-5-1), and
// a field that authors none has its longest: the alphabetically first end was
// Moose Jaw's 03, a kilometre with no instrument approach.
func TestACalmWindUsesTheLongestRunway(t *testing.T) {
	choice, found := runwayinuse.Select(mooseJaw(contract.Wind{Calm: true}), true, nil, mooseJawRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "11L", choice.Ident)
	assert.Equal(t, "calm wind, longest runway", choice.Reason)

	choice, found = runwayinuse.Select(mooseJaw(contract.Wind{Variable: true, SpeedKts: 3}), true, nil, mooseJawRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "11L", choice.Ident)
}

// Below five knots the wind picks neither the runway nor its end: three knots
// straight down 03 does not make it the runway in use, and three knots down
// 29R does not turn the field round.
func TestALightWindKeepsTheLongestRunway(t *testing.T) {
	choice, found := runwayinuse.Select(mooseJaw(contract.Wind{DirectionDeg: 290, SpeedKts: 3}), true, nil, mooseJawRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "11L", choice.Ident, "the calm wind runway, whatever the light wind's direction")
	assert.Equal(t, "light wind, longest runway", choice.Reason)

	choice, found = runwayinuse.Select(mooseJaw(contract.Wind{DirectionDeg: 30, SpeedKts: 4}), true, nil, mooseJawRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "11L", choice.Ident)

	// At five knots and above it is the runway most into the wind, as before.
	choice, found = runwayinuse.Select(mooseJaw(contract.Wind{DirectionDeg: 30, SpeedKts: 12}), true, nil, mooseJawRunways(), nil)
	require.True(t, found)
	assert.Equal(t, "03", choice.Ident)
	assert.Equal(t, "most into wind", choice.Reason)
}

// San Diego authors no flow. A four-knot wind backing from 200 to 160 turned
// its runway in use from 27 to 09, Ground sent the next departure to 09 while
// arrivals were still landing on 27, and it took off toward an A321 on final.
// The end its precision approach serves is its calm wind runway, whichever
// way the light wind blows: at San Diego that is the ILS to 09, beside a
// localizer and two RNAV approaches to 27.
func TestALightWindDoesNotTurnTheFieldRound(t *testing.T) {
	lindbergh := []contract.Runway{{Ends: []contract.RunwayEnd{
		{Ident: "09", LatitudeDeg: 32.7300, LongitudeDeg: -117.2050},
		{Ident: "27", LatitudeDeg: 32.7350, LongitudeDeg: -117.1750},
	}}}
	approaches := runwayinuse.ApproachPreference([]contract.Procedure{
		{Kind: contract.ProcedureApproach, Ident: "I09-Y", Approach: contract.ApproachILS, Runways: []string{"09"}},
		{Kind: contract.ProcedureApproach, Ident: "R09", Approach: contract.ApproachRNAV, Runways: []string{"09"}},
		{Kind: contract.ProcedureApproach, Ident: "L27", Approach: contract.ApproachLocaliser, Runways: []string{"27"}},
		{Kind: contract.ProcedureApproach, Ident: "R27-Y", Approach: contract.ApproachRNAV, Runways: []string{"27"}},
		{Kind: contract.ProcedureApproach, Ident: "R27-Z", Approach: contract.ApproachRNAV, Runways: []string{"27"}},
	})
	for _, direction := range []int{200, 160, 90, 270} {
		observed := contract.Observation{Station: "KSAN", Wind: contract.Wind{DirectionDeg: direction, SpeedKts: 4}}
		choice, found := runwayinuse.Select(observed, true, nil, lindbergh, approaches)
		require.True(t, found)
		assert.Equal(t, "09", choice.Ident, "four knots from %03d", direction)
	}
}

// Still nothing where nothing is reported: a calm wind runway is chosen in a
// calm, not in a silence.
func TestNoReportAtMooseJawStillChoosesNothing(t *testing.T) {
	_, found := runwayinuse.Select(contract.Observation{}, false, nil, mooseJawRunways(), nil)
	assert.False(t, found)
}
