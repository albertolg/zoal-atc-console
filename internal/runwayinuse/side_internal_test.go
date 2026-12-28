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

// ohare is O'Hare landing west on its three parallels, 27R the northernmost,
// from the runway ends the field publishes. A pilot landing has north on the right.
func ohare() *navdata.Airport {
	airport := &navdata.Airport{ICAO: "KORD", LatitudeDeg: 41.9786, LongitudeDeg: -87.9048}
	strip := func(east, west string, lat, eastLon, westLon float64) contract.Runway {
		return contract.Runway{Ends: []contract.RunwayEnd{
			{Ident: east, LatitudeDeg: lat, LongitudeDeg: eastLon}, {Ident: west, LatitudeDeg: lat, LongitudeDeg: westLon}}}
	}
	airport.Surface.Runways = []contract.Runway{
		strip("28C", "10C", 41.9657, -87.8916, -87.9316),
		strip("27R", "09L", 42.0028, -87.8993, -87.9268),
		strip("27C", "09C", 41.9882, -87.8880, -87.9290),
		{Ends: []contract.RunwayEnd{{Ident: "22R", LatitudeDeg: 41.9975, LongitudeDeg: -87.8796},
			{Ident: "04L", LatitudeDeg: 41.9817, LongitudeDeg: -87.9139}}},
	}
	lands := []string{"arrivals"}
	airport.Flows = []navdata.Flow{
		{Name: "West", Runways: []navdata.FlowRule{
			{Runway: "27C", Operations: lands}, {Runway: "28C", Operations: lands}, {Runway: "27R", Operations: lands}}},
		{Name: "Crossing", Runways: []navdata.FlowRule{
			{Runway: "27C", Operations: lands}, {Runway: "22R", Operations: lands}}},
		{Name: "Opposed", Runways: []navdata.FlowRule{
			{Runway: "27C", Operations: lands}, {Runway: "04L", Operations: lands}}},
	}
	return airport
}

// landings counts the runway each of three hundred arrivals from a bearing off the
// field is given.
func landings(t *testing.T, airport *navdata.Airport, flow string, bearingDeg float64) map[string]int {
	t.Helper()
	field := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	counts := map[string]int{}
	for i := range 300 {
		use, picked := pickUse(airport, flow, contract.RunwayQuery{Operation: contract.RunwayArrival,
			FlightID: fmt.Sprintf("flight-%d", i)}, "", nil, func() (geo.Point, bool) { return field.Destination(bearingDeg, 100), true })
		require.True(t, picked)
		counts[use.Runway]++
	}
	return counts
}

// An arrival to parallels lands on its own side: nobody from the north is given the
// southernmost, nor from the south the northernmost, and the middle one takes some
// of each.
func TestAnArrivalToParallelsLandsOnTheSideItComesFrom(t *testing.T) {
	airport := ohare()
	for _, bearing := range []float64{20, 50, 340} {
		counts := landings(t, airport, "West", bearing)
		assert.Zero(t, counts["28C"], "from %v", bearing)
		assert.InDelta(t, 200, counts["27R"], 40, "from %v", bearing)
		assert.InDelta(t, 100, counts["27C"], 40, "from %v", bearing)
	}
	for _, bearing := range []float64{130, 180, 230} {
		counts := landings(t, airport, "West", bearing)
		assert.Zero(t, counts["27R"], "from %v", bearing)
		assert.InDelta(t, 200, counts["28C"], 40, "from %v", bearing)
		assert.InDelta(t, 100, counts["27C"], 40, "from %v", bearing)
	}
}

// One from straight in, or to runways landed on in unlike directions, has no side.
// Two that converge have one: 22R's final is north of 27C's.
func TestAnArrivalWithNoSideIsSpreadOverEveryRunway(t *testing.T) {
	assert.Len(t, landings(t, ohare(), "West", 75), 3)
	assert.Len(t, landings(t, ohare(), "Opposed", 0), 2)
	assert.Len(t, landings(t, ohare(), "Opposed", 180), 2)
	assert.Equal(t, map[string]int{"22R": 300}, landings(t, ohare(), "Crossing", 0))
	assert.Equal(t, map[string]int{"27C": 300}, landings(t, ohare(), "Crossing", 180))
}

// The other ends an arrival could as well be given are the ones its side has: all of
// them from straight in, never the far parallel, and none an aircraft has stopped on.
func TestTheOtherRunwaysAnArrivalCouldBeGiven(t *testing.T) {
	airport := ohare()
	others := func(bearingDeg float64, given, stopped string) []string {
		field := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
		from := field.Destination(bearingDeg, 100)
		return othersFrom(airport, usesFor(airport, "West", contract.RunwayQuery{Operation: contract.RunwayArrival}, "", nil),
			given, func(end string) bool { return end == stopped }, func() (geo.Point, bool) { return from, true })
	}
	assert.ElementsMatch(t, []string{"27C", "27R"}, others(75, "28C", ""))
	assert.Equal(t, []string{"27R"}, others(75, "28C", "27C"))
	assert.Equal(t, []string{"27C"}, others(20, "27R", ""))
	assert.Equal(t, []string{"28C"}, others(180, "27C", ""))
}

// The side is the one the flight filed to come from, wherever it has got to, and a
// flight that filed nothing is still given a runway.
func TestTheSideIsReadFromWhatTheFlightFiled(t *testing.T) {
	ord := ohare()
	ord.Procedures = []contract.Procedure{{Kind: contract.ProcedureSTAR, Ident: "SOUTH1", AllRunways: true,
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: "NOFIX"}}}}}}
	fields := &Fields{dataset: stored(t, ord, &navdata.Airport{ICAO: "KMKE", LatitudeDeg: 42.947, LongitudeDeg: -87.897})}
	from, known := fields.comesFrom(t.Context(), ord, contract.RunwayQuery{Origin: "KMKE"})()
	require.True(t, known)
	assert.InDelta(t, 42.947, from.LatitudeDeg, 0.001)
	_, known = fields.comesFrom(t.Context(), ord, contract.RunwayQuery{})()
	assert.False(t, known)
	_, known = fields.comesFrom(t.Context(), ord, contract.RunwayQuery{Origin: "ZZZZ"})()
	assert.False(t, known)
	from, known = fields.comesFrom(t.Context(), ord, contract.RunwayQuery{Procedure: "SOUTH1", Origin: "KMKE"})()
	require.True(t, known, "a gate that cannot be placed falls back to the origin")
	assert.InDelta(t, 42.947, from.LatitudeDeg, 0.001)

	query := contract.RunwayQuery{Operation: contract.RunwayArrival}
	filed := query.Filed(contract.FlightPlan{Origin: "KMKE", Destination: "KORD"}, "KORD")
	assert.Equal(t, "KMKE", filed.Origin)
	elsewhere := query.Filed(contract.FlightPlan{Origin: "KMKE", Destination: "KMDW"}, "KORD")
	assert.Empty(t, elsewhere.Origin, "a plan to another field says nothing about this one")
}
