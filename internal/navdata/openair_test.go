package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Ottawa's own published airspace, transcribed from the shipped file: the
// control zone the tower works, the Class C column above it, and the Class B
// that is not Ottawa Terminal's however much it is named after the city.
const ottawaAirspace = `AC CTR
AN OTTAWA/MACDONALD-CARTIER INTL
AL GND
AH 3000 MSL
DP 45:50:00 N 076:10:00 W
DP 45:50:00 N 075:10:00 W
DP 44:50:00 N 075:10:00 W
DP 44:50:00 N 076:10:00 W

AC C
AN OTTAWA
AL 1500 MSL
AH 2499 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W

AC C
AN OTTAWA
AL 2500 MSL
AH 4999 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W

AC C
AN OTTAWA
AL 5000 MSL
AH 12500 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W

AC B
AN OTTAWA
AL 12501 MSL
AH 17999 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W
`

const cyowLat, cyowLon = 45.3225, -75.6692

func TestPublishedAirspaceIsReadAsClassNameFloorCeilingAndBoundary(t *testing.T) {
	published := navdata.ParseControlledAirspace(ottawaAirspace)
	require.Len(t, published, 5)

	zone := published[0]
	assert.Equal(t, "CTR", zone.Class)
	assert.Equal(t, "OTTAWA/MACDONALD-CARTIER INTL", zone.Name)
	assert.Equal(t, 0.0, zone.FloorFt, "GND is the surface, and it is a real floor")
	assert.Equal(t, 3000.0, zone.CeilingFt)
	require.Len(t, zone.Points, 4)
	assert.InDelta(t, 45.8333, zone.Points[0].LatitudeDeg, 0.001)
	assert.InDelta(t, -76.1667, zone.Points[0].LongitudeDeg, 0.001,
		"west is negative, and the file names the hemisphere rather than signing it")
}

// The finding this exists for. A terminal area is the column that reaches the
// ground, not the class letter: in the United States it is Class B off the
// surface, and in Canada Class B is 12,500 to 18,000 and belongs to the centre.
func TestTheTerminalAreaStopsWhereTheColumnStops(t *testing.T) {
	column, found := navdata.TerminalArea(
		navdata.ParseControlledAirspace(ottawaAirspace), cyowLat, cyowLon)
	require.True(t, found)

	assert.Len(t, column, 3, "the three Class C slabs, and not the Class B above them")
	ceiling := 0.0
	for _, volume := range column {
		if volume.CeilingFt > ceiling {
			ceiling = volume.CeilingFt
		}
		assert.Less(t, volume.FloorFt, 12501.0,
			"Ottawa's Class B is low-level controlled airspace, and is a centre's to work")
	}
	assert.Equal(t, 12500.0, ceiling, "Ottawa Terminal tops at twelve thousand five hundred")
}

// The same rule, the other jurisdiction: Class B off the surface is exactly the
// terminal area, and refusing it because of the letter would lose every US
// Class B field.
func TestClassBOffTheSurfaceIsATerminalArea(t *testing.T) {
	published := navdata.ParseControlledAirspace(`AC B
AN NEW YORK
AL GND
AH 7000 MSL
DP 41:00:00 N 074:30:00 W
DP 41:00:00 N 073:00:00 W
DP 40:00:00 N 073:00:00 W
DP 40:00:00 N 074:30:00 W
`)
	column, found := navdata.TerminalArea(published, 40.6398, -73.7789)
	require.True(t, found)
	require.Len(t, column, 1)
	assert.Equal(t, 0.0, column[0].FloorFt)
	assert.Equal(t, 7000.0, column[0].CeilingFt)
}

// A gap is somebody else's sky. A column that stops has stopped, and whatever
// is above it does not join on because it shares a name.
func TestAirspaceAboveAGapIsNotThisFieldsTerminalArea(t *testing.T) {
	published := navdata.ParseControlledAirspace(`AC C
AN SOMEWHERE
AL GND
AH 5000 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W

AC C
AN SOMEWHERE
AL 9000 MSL
AH 20000 MSL
DP 46:00:00 N 076:20:00 W
DP 46:00:00 N 075:00:00 W
DP 44:40:00 N 075:00:00 W
DP 44:40:00 N 076:20:00 W
`)
	column, found := navdata.TerminalArea(published, cyowLat, cyowLon)
	require.True(t, found)
	require.Len(t, column, 1)
	assert.Equal(t, 5000.0, column[0].CeilingFt,
		"four thousand feet of somebody else's airspace is not a rounding convention")
}

// A field with a published terminal position and no terminal area over it gets
// nothing. Hamilton is the live case: its own control zone, under Toronto's
// terminal area, and no volume of its own to be given.
func TestAFieldWithNoTerminalAreaOverItGetsNoAirspace(t *testing.T) {
	_, found := navdata.TerminalArea(
		navdata.ParseControlledAirspace(ottawaAirspace), 51.4775, -0.4614)
	assert.False(t, found, "airspace over Ottawa is not airspace over Heathrow")
}

// The join adds no position, and takes the role from the one the field already
// publishes rather than from anything in the airspace file.
func TestTheJoinGivesAPublishedTerminalPositionItsAirspace(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYOW": {
			ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl",
			LatitudeDeg: cyowLat, LongitudeDeg: cyowLon, TransitionAltFt: 18000,
			Frequencies: []navdata.Frequency{
				{Hz: 121900000, Name: "OTTAWA GND", Service: navdata.ServiceGround},
				{Hz: 118800000, Name: "OTTAWA TWR", Service: navdata.ServiceTower},
				{Hz: 128175000, Name: "OTTAWA DEP", Service: navdata.ServiceDeparture},
			},
		},
		// A field with terminal airspace over it and no terminal position of
		// its own. Nothing is invented for it.
		"CYRO": {
			ICAO: "CYRO", Name: "Ottawa/Rockcliffe",
			LatitudeDeg: cyowLat, LongitudeDeg: cyowLon,
			Frequencies: []navdata.Frequency{
				{Hz: 118000000, Name: "ROCKCLIFFE TWR", Service: navdata.ServiceTower},
			},
		},
	}
	facilities := navdata.TerminalFacilities(
		airports, navdata.ParseControlledAirspace(ottawaAirspace))

	require.Len(t, facilities, 1, "one published terminal position, one facility")
	departure := facilities[0]
	assert.Equal(t, contract.RoleDeparture, departure.Role)
	assert.Equal(t, "CYOW", departure.ICAO)
	assert.Equal(t, []contract.FrequencyHz{128175000}, departure.Frequencies)
	assert.Len(t, departure.Airspace, 3)

	assert.True(t, departure.Covers(cyowLat, cyowLon, 12000),
		"a climb to twelve thousand is this position's to give")
	assert.False(t, departure.Covers(cyowLat, cyowLon, 32000),
		"a cruise level is not, and never was")
}

// Class C is designated around a primary airport with an operating tower and
// a radar approach control, and that approach control works every satellite
// under it (AIM 3-2-4). Gatineau is uncontrolled, inside Ottawa's Class C, and
// publishes Ottawa Terminal's own frequencies as "OTTAWA TRML" so its pilots can
// find them. Given Ottawa's terminal area as if it were its own approach
// control, it answered for the sky over Ottawa: a departure out of CYOW was sent
// by the centre "back to Ottawa/Gatineau Approach one two seven point seven".
func TestASatelliteFieldDoesNotOwnThePrimarysTerminalArea(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYOW": {
			ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl",
			LatitudeDeg: cyowLat, LongitudeDeg: cyowLon, TransitionAltFt: 18000,
			Frequencies: []navdata.Frequency{
				{Hz: 118800000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 128175000, Name: "DEP", Service: navdata.ServiceDeparture},
				{Hz: 135150000, Name: "ARR", Service: navdata.ServiceApproach},
			},
		},
		// Alphabetically first, which is how it won the tie before.
		"CYND": {
			ICAO: "CYND", Name: "Ottawa/Gatineau",
			LatitudeDeg: 45.5217, LongitudeDeg: -75.5636,
			Frequencies: []navdata.Frequency{
				{Hz: 122300000, Name: "CTAF", Service: navdata.ServiceAdvisory},
				{Hz: 127700000, Name: "OTTAWA TRML", Service: navdata.ServiceApproach},
				{Hz: 128175000, Name: "OTTAWA TRML", Service: navdata.ServiceApproach},
			},
		},
	}
	facilities := navdata.TerminalFacilities(airports, navdata.ParseControlledAirspace(ottawaAirspace))

	require.NotEmpty(t, facilities)
	for _, facility := range facilities {
		assert.Equal(t, "CYOW", facility.ICAO, "the terminal area is the primary airport's")
	}
}

// Montreal's terminal column was drawn nearer to CSZ8, Sacre-Coeur hospital's
// helipad, than to Trudeau. The helipad lists Montreal Tower's 119.9, so it read
// as a towered field; it took the column and, publishing no departure or
// approach position to give it to, left Montreal with no terminal area at all.
// Departure at CYUL climbed nobody and handed a departure to the centre at
// 3,000 feet. A field with no terminal position of its own is never the one
// a terminal area belongs to.
func TestAFieldWithNoTerminalPositionDoesNotTakeTheColumn(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYOW": {
			ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl",
			LatitudeDeg: cyowLat + 0.05, LongitudeDeg: cyowLon,
			Frequencies: []navdata.Frequency{
				{Hz: 118800000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 128175000, Name: "DEP", Service: navdata.ServiceDeparture},
			},
		},
		// Nearer the middle of the column, listing the primary's tower.
		"CSZ8": {
			ICAO: "CSZ8", Name: "Helipad",
			LatitudeDeg: 45.33, LongitudeDeg: -75.66,
			Frequencies: []navdata.Frequency{
				{Hz: 118800000, Name: "OTTAWA TWR", Service: navdata.ServiceTower},
			},
		},
	}
	facilities := navdata.TerminalFacilities(airports, navdata.ParseControlledAirspace(ottawaAirspace))

	require.Len(t, facilities, 1)
	assert.Equal(t, "CYOW", facilities[0].ICAO)
	assert.True(t, facilities[0].Covers(cyowLat, cyowLon, 6000))
}

// A control area over a whole country is not a field's terminal area, however
// it stacks. AUCKLAND CTA/C runs from 1,500 feet to FL600 over 380 miles, sat
// on Gisborne's 2,500-foot tower zone, and made Gisborne Approach the owner of
// the sky AC21 crossed 200 miles out of Auckland.
func TestAControlAreaOverACountryIsNotATerminalArea(t *testing.T) {
	published := navdata.ParseControlledAirspace(`AC CTR
AN GISBORNE CTR/D
AL GND
AH 2500 MSL
DP 38:30:00 S 177:50:00 E
DP 38:30:00 S 178:10:00 E
DP 38:50:00 S 178:10:00 E
DP 38:50:00 S 177:50:00 E

AC C
AN AUCKLAND CTA/C
AL 1500 MSL
AH 60000 MSL
DP 33:40:00 S 166:00:00 E
DP 33:40:00 S 179:00:00 W
DP 40:00:00 S 179:00:00 W
DP 40:00:00 S 166:00:00 E

AC C
AN BAY CTA/C
AL 2500 MSL
AH 13500 MSL
DP 38:00:00 S 177:30:00 E
DP 38:00:00 S 178:30:00 E
DP 39:10:00 S 178:30:00 E
DP 39:10:00 S 177:30:00 E
`)
	column, found := navdata.TerminalArea(published, -38.663, 177.978)
	require.True(t, found)
	require.Len(t, column, 1, "the bay's own area, and not Auckland's")
	assert.Equal(t, 13500.0, column[0].CeilingFt)
}

// Toronto's terminal area as published, simplified: Pearson's and Billy
// Bishop's control zones to 2,500 feet, a low shelf over Billy Bishop alone,
// and the rings drawn round Pearson that both fields sit under.
const torontoAirspace = `AC CTR
AN TORONTO
AL GND
AH 2500 MSL
DP 43:50:00 N 079:50:00 W
DP 43:50:00 N 079:25:00 W
DP 43:30:00 N 079:25:00 W
DP 43:30:00 N 079:50:00 W

AC CTR
AN TORONTO/CITY CENTRE
AL GND
AH 2500 MSL
DP 43:42:00 N 079:30:00 W
DP 43:42:00 N 079:18:00 W
DP 43:33:00 N 079:18:00 W
DP 43:33:00 N 079:30:00 W

AC C
AN TORONTO
AL 1701 MSL
AH 2000 MSL
DP 43:45:00 N 079:28:00 W
DP 43:45:00 N 079:10:00 W
DP 43:25:00 N 079:10:00 W
DP 43:25:00 N 079:28:00 W

AC C
AN TORONTO
AL 2501 MSL
AH 4500 MSL
DP 44:20:00 N 080:20:00 W
DP 44:20:00 N 078:55:00 W
DP 43:00:00 N 078:55:00 W
DP 43:00:00 N 080:20:00 W

AC C
AN TORONTO
AL 4501 MSL
AH 12500 MSL
DP 44:20:00 N 080:20:00 W
DP 44:20:00 N 078:55:00 W
DP 43:00:00 N 078:55:00 W
DP 43:00:00 N 080:20:00 W
`

// A volume two towered fields both sit under is the one its rings are drawn
// round. Billy Bishop stacked the low shelf over itself and Pearson did not,
// so the two columns differed, both were primary, and both owned the ring from
// 4,500 to 12,500 feet. Billy Bishop answered for it, and ACA122 climbing out
// of Pearson was handed by Toronto Center to Billy Bishop Approach and back,
// over and over.
func TestTwoTowersUnderOneTerminalAreaDoNotBothOwnIt(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYYZ": {
			ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl",
			LatitudeDeg: 43.6772, LongitudeDeg: -79.6306,
			Frequencies: []navdata.Frequency{
				{Hz: 118700000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 128800000, Name: "DEP", Service: navdata.ServiceDeparture},
			},
		},
		"CYTZ": {
			ICAO: "CYTZ", Name: "Billy Bishop Toronto City",
			LatitudeDeg: 43.6275, LongitudeDeg: -79.3962,
			Frequencies: []navdata.Frequency{
				{Hz: 118200000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 133400000, Name: "APP", Service: navdata.ServiceApproach},
			},
		},
	}
	facilities := navdata.TerminalFacilities(airports, navdata.ParseControlledAirspace(torontoAirspace))
	require.NotEmpty(t, facilities)

	// Where ACA122 was: 18 miles north-west of Pearson at 11,500 feet.
	const lat, lon, alt = 43.9336, -79.9125, 11555
	pearson, bishop := false, false
	for _, facility := range facilities {
		if !facility.Covers(lat, lon, alt) {
			continue
		}
		switch facility.ICAO {
		case "CYYZ":
			pearson = true
		case "CYTZ":
			bishop = true
		}
	}
	assert.True(t, pearson, "the rings round Pearson are Pearson's")
	assert.False(t, bishop, "and not Billy Bishop's as well")

	shelf := false
	for _, facility := range facilities {
		if facility.ICAO == "CYTZ" && facility.Covers(43.6275, -79.3962, 1800) {
			shelf = true
		}
	}
	assert.True(t, shelf, "the shelf only Billy Bishop is under stays its own")
}

// runwayOf is a runway of a length, laid north from a field.
func runwayOf(latitude, longitude, lengthNM float64) contract.Surface {
	return contract.Surface{Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
		{Ident: "18", LatitudeDeg: latitude, LongitudeDeg: longitude},
		{Ident: "36", LatitudeDeg: latitude + lengthNM/60, LongitudeDeg: longitude},
	}}}}
}

// One shelf of Vancouver's terminal area, published as "VANCOUVER" and drawn
// so its middle is nearer Boundary Bay than Vancouver Intl, as the real
// shelves are. Victoria sits under it too.
const vancouverShelf = `AC C
AN VANCOUVER
AL GND
AH 12500 MSL
DP 48:30:00 N 123:36:00 W
DP 49:30:00 N 123:36:00 W
DP 49:30:00 N 122:00:00 W
DP 48:30:00 N 122:00:00 W
`

// Boundary Bay publishes Vancouver's departure frequency, "VANCOUVER DEP"
// 132.3, for its pilots to find; ACA252 climbing out of Vancouver was handed
// to "Boundary Bay Departure" at 5,000 feet and on to Victoria. The shelf is
// Vancouver's (AIM 3-2-4).
func TestATerminalAreaIsItsPrimaryAirportsAndNotASatellites(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"CYVR": {
			ICAO: "CYVR", Name: "Vancouver Intl", City: "Vancouver",
			LatitudeDeg: 49.1939, LongitudeDeg: -123.1844, Surface: runwayOf(49.1939, -123.1844, 1.9),
			Frequencies: []navdata.Frequency{
				{Hz: 118700000, Name: "Tower South", Service: navdata.ServiceTower},
				{Hz: 132300000, Name: "Departure South", Service: navdata.ServiceDeparture},
			},
		},
		"CZBB": {
			ICAO: "CZBB", Name: "Boundary Bay", City: "Vancouver",
			LatitudeDeg: 49.0742, LongitudeDeg: -123.0075, Surface: runwayOf(49.0742, -123.0075, 0.6),
			Frequencies: []navdata.Frequency{
				{Hz: 118100000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 132300000, Name: "VANCOUVER DEP", Service: navdata.ServiceDeparture},
			},
		},
		"CYYJ": {
			ICAO: "CYYJ", Name: "Victoria Intl", City: "Victoria",
			LatitudeDeg: 48.6469, LongitudeDeg: -123.4258, Surface: runwayOf(48.6469, -123.4258, 1.2),
			Frequencies: []navdata.Frequency{
				{Hz: 119100000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 125450000, Name: "APP", Service: navdata.ServiceApproach},
			},
		},
	}
	facilities := navdata.TerminalFacilities(airports, navdata.ParseControlledAirspace(vancouverShelf))

	// Where Center sent ACA252 to Boundary Bay Departure: 49.2351, -123.3846.
	owners := map[string]bool{}
	for _, facility := range facilities {
		if facility.Covers(49.2351, -123.3846, 5155) {
			owners[facility.ICAO] = true
		}
	}
	assert.Equal(t, map[string]bool{"CYVR": true}, owners)
}

// A base beside a city is under the city's terminal area. Davis-Monthan's
// runway is longer than Tucson Intl's and it sits nearer the area's middle;
// "TUCSON" is still Tucson Intl's.
func TestAMilitaryFieldDoesNotTakeTheCitysTerminalArea(t *testing.T) {
	const tucson = `AC C
AN TUCSON
AL GND
AH 12000 MSL
DP 31:50:00 N 111:20:00 W
DP 32:30:00 N 111:20:00 W
DP 32:30:00 N 110:40:00 W
DP 31:50:00 N 110:40:00 W
`
	airports := map[string]*navdata.Airport{
		"KTUS": {
			ICAO: "KTUS", Name: "Tucson Intl", City: "Tucson",
			LatitudeDeg: 32.1161, LongitudeDeg: -110.9410, Surface: runwayOf(32.1161, -110.9410, 1.8),
			Frequencies: []navdata.Frequency{
				{Hz: 118300000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 119400000, Name: "Tucson Approach", Service: navdata.ServiceApproach},
			},
		},
		"KDMA": {
			ICAO: "KDMA", Name: "Davis-Monthan AFB", City: "Tucson",
			LatitudeDeg: 32.1665, LongitudeDeg: -110.8830, Surface: runwayOf(32.1665, -110.8830, 2.2),
			Frequencies: []navdata.Frequency{
				{Hz: 119900000, Name: "TWR", Service: navdata.ServiceTower},
				{Hz: 125100000, Name: "TUCSON APP", Service: navdata.ServiceApproach},
			},
		},
	}
	facilities := navdata.TerminalFacilities(airports, navdata.ParseControlledAirspace(tucson))
	owners := map[string]bool{}
	for _, facility := range facilities {
		if facility.Covers(32.15, -110.9, 6000) {
			owners[facility.ICAO] = true
		}
	}
	assert.Equal(t, map[string]bool{"KTUS": true}, owners)
}
