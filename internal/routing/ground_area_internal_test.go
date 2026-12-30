package routing

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// A field drawn for these tests: two runways north to south, 17L/35R two
// kilometres east of the terminal and 16R/34L two kilometres west, one across
// them in the south, 08/26, and stands spread along the terminal between.

var fieldMiddle = geo.At(40, -100)

// onField is a point that many metres east and north of the terminal.
func onField(east, north float64) geo.Point {
	up := fieldMiddle.Destination(0, north/metersPerNauticalMile)
	return up.Destination(90, east/metersPerNauticalMile)
}

func taxiing(east, north float64) contract.AircraftState {
	at := onField(east, north)
	return contract.AircraftState{LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, OnGround: true}
}

func pavement(first, second string, fromEast, fromNorth, toEast, toNorth float64) contract.Runway {
	from, to := onField(fromEast, fromNorth), onField(toEast, toNorth)
	return contract.Runway{Ends: []contract.RunwayEnd{
		{Ident: first, LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg},
		{Ident: second, LatitudeDeg: to.LatitudeDeg, LongitudeDeg: to.LongitudeDeg},
	}}
}

func drawnField(labels ...string) (navdata.Airport, []contract.StationView) {
	airport := navdata.Airport{ICAO: "TEST", LatitudeDeg: fieldMiddle.LatitudeDeg, LongitudeDeg: fieldMiddle.LongitudeDeg}
	airport.Surface.Runways = []contract.Runway{
		pavement("17L", "35R", 2000, 1500, 2000, -1500),
		pavement("16R", "34L", -2000, 1500, -2000, -1500),
		pavement("08", "26", -1000, -2500, 1000, -2500),
	}
	for east := -450.0; east <= 450; east += 100 {
		stand := onField(east, 0)
		airport.Stands = append(airport.Stands, navdata.Stand{LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg})
	}
	var stations []contract.StationView
	for i, label := range labels {
		hz := contract.FrequencyHz(121_100_000 + 100_000*i)
		airport.Frequencies = append(airport.Frequencies, navdata.Frequency{Name: label, Hz: hz})
		stations = append(stations, contract.StationView{ID: label, Role: contract.RoleGround, FrequencyHz: hz, Name: label})
	}
	return airport, stations
}

// worked is the frequency that works an aircraft, of the positions open.
func worked(t *testing.T, field *groundField, airport navdata.Airport, open []contract.StationView, at contract.AircraftState) float64 {
	t.Helper()
	require.NotNil(t, field, "the field is divided")
	directory := &Directory{}
	directory.groundFields.Store("TEST", field)
	station, found := directory.byArea(context.Background(), "TEST", airport, open, open, at)
	require.True(t, found)
	return float64(station.FrequencyHz) / 1e6
}

// The table's sides divide the field, as the FAA writes Denver: east and west.
func TestTheTableGivesEachGroundPositionItsSide(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, []runwayinuse.GroundPosition{
		{FrequencyMHz: 121.1, Side: "east"}, {FrequencyMHz: 121.2, Side: "west"},
	}, runwayinuse.GroundSplit{})

	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(1500, 800)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(-1500, -800)))
}

// The table and the dataset are not always of one cycle. A position the table
// does not know takes what the others leave.
func TestAPositionTheTableDoesNotKnowTakesTheRest(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, []runwayinuse.GroundPosition{
		{FrequencyMHz: 121.1, Side: "east"}, {FrequencyMHz: 127.5, Side: "west"},
	}, runwayinuse.GroundSplit{})

	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(1500, 0)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(-1500, 0)), "opposite the one that is known")
}

// A position given runways works the pavement nearer them than any other's,
// as the FAA writes Atlanta.
func TestTheTableGivesEachGroundPositionItsRunways(t *testing.T) {
	airport, stations := drawnField("GND", "GND", "GND")
	field := groundAreas(airport, stations, []runwayinuse.GroundPosition{
		{FrequencyMHz: 121.1, Runways: []string{"17L/35R"}},
		{FrequencyMHz: 121.2, Runways: []string{"16R/34L"}},
		{FrequencyMHz: 121.3, Runways: []string{"08/26"}},
	}, runwayinuse.GroundSplit{})

	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(1700, 500)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(-1700, 500)))
	assert.Equal(t, 121.3, worked(t, field, airport, stations, taxiing(0, -2200)))
}

// A runway the field does not have is a table for another field's pavement:
// nothing in it is believed, and the field is divided as if it said nothing.
func TestARunwayTheFieldDoesNotHaveIsNotBelieved(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, []runwayinuse.GroundPosition{
		{FrequencyMHz: 121.1, Runways: []string{"04/22"}}, {FrequencyMHz: 121.2, Runways: []string{"08/26"}},
	}, runwayinuse.GroundSplit{})

	require.NotNil(t, field)
	assert.Equal(t, groundStrips, field.kind)
}

// With no table, the names the field publishes say it: Calgary writes
// "GND (W)" and "GND (E)", Dublin "Grd" and "Grd Nth".
func TestPublishedNamesDivideTheField(t *testing.T) {
	airport, stations := drawnField("GND (W)", "GND (E)")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})
	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(-900, 300)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(900, 300)))

	airport, stations = drawnField("Dublin Grd", "Dublin Grd Nth")
	field = groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(0, 900)))
	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(0, -900)), "the one with no word is the other side")
}

// Toronto's third position is the middle of the field.
func TestAPositionPublishedAsTheCentreWorksTheMiddle(t *testing.T) {
	airport, stations := drawnField("Ground West", "Ground East", "Ground Center")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})

	assert.Equal(t, 121.3, worked(t, field, airport, stations, taxiing(0, 300)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(1400, 100)))
	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(-1400, 100)))
}

// The centre reaches as far as holds its share of the stands. A fixed distance
// gave Toronto's the whole terminal.
func TestTheCentreHoldsItsShareOfTheStands(t *testing.T) {
	airport, stations := drawnField("Ground West", "Ground East", "Ground Center")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})

	counts := map[float64]int{}
	for _, stand := range airport.Stands {
		at := contract.AircraftState{LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg, OnGround: true}
		counts[worked(t, field, airport, stations, at)]++
	}
	assert.Equal(t, 10, counts[121.1]+counts[121.2]+counts[121.3])
	for _, held := range counts {
		assert.InDelta(t, 3, held, 2, "none has the terminal to itself: %v", counts)
	}
	assert.Len(t, counts, 3)
}

// A name that says what a position does is no part of the field, and a field
// that has one is not divided by area.
func TestAFieldWithAnApronPositionIsNotDividedByArea(t *testing.T) {
	airport, stations := drawnField("Geneva Apron", "Geneva Ground")
	assert.Nil(t, groundAreas(airport, stations, nil, runwayinuse.GroundSplit{}))
}

// Kennedy's second frequency is a spare, and the table says so.
func TestAFieldTheTableDoesNotDivideIsLeftAlone(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	assert.Nil(t, groundAreas(airport, stations, nil, runwayinuse.GroundSplit{Divider: runwayinuse.DividerNone}))
}

// Nothing published: strips along the main runways, here north to south, so
// the first position has the west of the field and the second the east.
func TestAFieldNothingIsPublishedAboutIsCutAlongItsRunways(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})

	require.NotNil(t, field)
	assert.InDelta(t, 0, field.dividerDeg, 1, "two runways north to south outweigh the one across")
	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(-1200, 1000)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(1200, 1000)))
	assert.Equal(t, 121.2, worked(t, field, airport, stations, taxiing(1200, -2400)), "an aircraft that taxis along the runway stays with one position")
}

// The table may turn the cut across the runways.
func TestTheTableMayCutAcrossTheRunways(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{Divider: runwayinuse.DividerPerpendicular})

	north := worked(t, field, airport, stations, taxiing(1200, 1000))
	south := worked(t, field, airport, stations, taxiing(1200, -1000))
	assert.NotEqual(t, north, south)
	assert.Equal(t, north, worked(t, field, airport, stations, taxiing(-1200, 1000)))
}

// Each strip holds as many stands as the next, wherever the terminal is.
func TestStripsShareTheStands(t *testing.T) {
	airport, stations := drawnField("GND", "GND")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})

	counts := map[float64]int{}
	for _, stand := range airport.Stands {
		at := contract.AircraftState{LatitudeDeg: stand.LatitudeDeg, LongitudeDeg: stand.LongitudeDeg, OnGround: true}
		counts[worked(t, field, airport, stations, at)]++
	}
	assert.Equal(t, map[float64]int{121.1: 5, 121.2: 5}, counts)
}

// With one position open it works the whole field, and with the east closed
// an aircraft there goes to the nearest open one.
func TestAClosedPositionsAreaGoesToTheOpenOneNearest(t *testing.T) {
	airport, stations := drawnField("GND", "GND", "GND")
	field := groundAreas(airport, stations, nil, runwayinuse.GroundSplit{})
	require.NotNil(t, field)

	directory := &Directory{}
	directory.groundFields.Store("TEST", field)
	station, found := directory.byArea(context.Background(), "TEST", airport, stations, stations[:2], taxiing(1500, 0))
	require.True(t, found)
	assert.Equal(t, stations[1].FrequencyHz, station.FrequencyHz, "the middle strip is next to the east one")
}

// Dallas publishes two positions for its east side. Either works an aircraft
// there, and with no load kept it is the first.
func TestTwoPositionsForOneSideAreBothItsPositions(t *testing.T) {
	airport, stations := drawnField("GND", "GND", "GND")
	field := groundAreas(airport, stations, []runwayinuse.GroundPosition{
		{FrequencyMHz: 121.1, Side: "east"}, {FrequencyMHz: 121.2, Side: "east"}, {FrequencyMHz: 121.3, Side: "west"},
	}, runwayinuse.GroundSplit{})

	assert.Equal(t, 121.1, worked(t, field, airport, stations, taxiing(1500, 0)))
	assert.Equal(t, 121.3, worked(t, field, airport, stations, taxiing(-1500, 0)))
}

// An aircraft that is not on the field is not in any part of it.
func TestAnAircraftAwayFromTheFieldIsInNoArea(t *testing.T) {
	airport, stations := drawnField("GND (W)", "GND (E)")
	directory := &Directory{}
	_, found := directory.byArea(context.Background(), "TEST", airport, stations, stations, taxiing(30000, 0))
	assert.False(t, found)
}

// "Ground 1" is the first position and not runway 01; "GND (18R/36L)" is a
// runway.
func TestWhatAPublishedNameSays(t *testing.T) {
	for label, want := range map[string]groundWords{
		"Heathrow Ground 1":       {},
		"GND (18R/36L)":           {runways: []string{"18R/36L"}},
		"GND (18L/36R, 18C/36C)":  {runways: []string{"18L/36R", "18C/36C"}},
		"Brussels Ground South":   {side: "south"},
		"SE GND":                  {side: "southeast"},
		"KENNEDY GND":             {},
		"Ground North East Apron": {},
	} {
		assert.Equal(t, want, readGroundLabel(label), label)
	}
}
