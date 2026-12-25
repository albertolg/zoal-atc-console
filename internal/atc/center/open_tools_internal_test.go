package center

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The open tier has one tool per source of data, not one per question
// (docs/architecture/lookups.md). Each returns its whole record decoded and
// labelled for the model to find the answer in. Every number in the model's
// sentence must still be one a tool returned.

// centreOverOttawa is a centre with the ports most records read, over the
// Ottawa basin, with an aircraft at the given state.
func centreOverOttawa(ownship contract.AircraftState) (*Module, contract.Input) {
	ottawa := contract.Airport{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl", City: "Ottawa",
		Country: "CAN", LatitudeDeg: 45.32, LongitudeDeg: -75.67, ElevationFt: 374,
		Procedures: []contract.Procedure{
			{Kind: contract.ProcedureSTAR, Ident: "BOXUM7", Runways: []string{"14L", "32R"},
				Transitions: []string{"WILLO"},
				Segments: []contract.ProcedureSegment{
					{Kind: contract.SegmentEnroute, Transition: "WILLO", Legs: []contract.ProcedureLeg{
						{Fix: "WILLO", Path: "TF"}, {Fix: "EPH", Path: "TF", AltitudeFt: 10000, AltitudeRule: "+"}}},
					{Kind: contract.SegmentRunway, Transition: "RW14L", Runways: []string{"14L"},
						Legs: []contract.ProcedureLeg{{Fix: "BOXUM", Path: "TF", AltitudeFt: 4000, AltitudeRule: "B"}}},
				}},
			{Kind: contract.ProcedureSID, Ident: "OTTDW1", Runways: []string{"14L"}},
			{Kind: contract.ProcedureApproach, Ident: "I14L", Runways: []string{"14L"}, Approach: contract.ApproachILS},
		}}
	m := &Module{
		airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			if icao != "CYOW" {
				return contract.Airport{}, false, nil
			}
			return ottawa, true, nil
		}),
		fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			if ident != "EPH" {
				return contract.Fix{}, false, nil
			}
			return contract.Fix{Ident: "EPH", LatitudeDeg: 45.5, LongitudeDeg: -72.0}, true, nil
		}),
	}
	input := contract.Input{
		OccurredAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		Station:    contract.StationView{ID: "CZUL_CTR", Country: "CAN"},
		World:      contract.WorldView{Ownship: ownship},
	}
	return m, input
}

func cruising() contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: 45.6, LongitudeDeg: -75.0, AltitudeFtMSL: 38000,
		PressureAltitudeKnown: true, PressureAltitudeFt: 38000,
		GroundspeedKts: 480, HeadingDeg: 90, GroundTrackDeg: 90, GroundTrackKnown: true,
		IndicatedAirspeedKts: 290, SquawkCode: 1200, AircraftType: "B738",
	}
}

// flatGround is terrain with one height everywhere, on the basis the test
// chooses.
type flatGround struct {
	altitude int
	basis    contract.TerrainBasis
	err      error
}

func (g *flatGround) Minimum(context.Context, contract.TerrainQuery) (contract.TerrainMinimum, error) {
	if g.err != nil {
		return contract.TerrainMinimum{}, g.err
	}
	return contract.TerrainMinimum{AltitudeFt: g.altitude, Basis: g.basis}, nil
}

func (g *flatGround) Ground(context.Context, []geo.Point) (float64, bool, error) {
	return float64(g.altitude), g.err == nil && g.basis == contract.TerrainMesh, g.err
}

// A tool with no record reports that, rather than returning an empty string the
// model would read as an answer.
func TestAProcedureIsListedOrDescribed(t *testing.T) {
	m, _ := centreOverOttawa(cruising())

	listed, ok := m.proceduresRecord(context.Background(), "CYOW", "arrivals", "")
	require.True(t, ok)
	assert.Equal(t, "CYOW arrivals: BOXUM7", listed)

	// Only the kind asked for is described: a departure is not an arrival.
	_, ok = m.proceduresRecord(context.Background(), "CYOW", "arrivals", "OTTDW1")
	assert.False(t, ok)
	listed, ok = m.proceduresRecord(context.Background(), "CYOW", "departures", "")
	require.True(t, ok)
	assert.Equal(t, "CYOW departures: OTTDW1", listed)

	// An approach is listed with the runway it serves.
	listed, ok = m.proceduresRecord(context.Background(), "CYOW", "approaches", "")
	require.True(t, ok)
	assert.Contains(t, listed, "runway 14L")

	// One procedure by name gives its whole record: its runways, and every fix
	// with the altitude published at it.
	detailed, ok := m.proceduresRecord(context.Background(), "CYOW", "arrivals", "boxum7")
	require.True(t, ok)
	assert.Contains(t, detailed, "BOXUM7 (star) runways 14L, 32R")
	assert.Contains(t, detailed, "enroute WILLO: WILLO, EPH +10000 ft")
	assert.Contains(t, detailed, "runway RW14L: BOXUM B4000 ft")

	_, ok = m.proceduresRecord(context.Background(), "NOWHER", "arrivals", "")
	assert.False(t, ok, "a field the dataset does not know")
	_, ok = m.proceduresRecord(context.Background(), "CYOW", "nonesuch", "")
	assert.False(t, ok, "a kind no procedure is")
}

// A place is described from the aircraft: distance, true and magnetic bearing,
// which side of it the aircraft is on, and time at the present groundspeed.
func TestAPlaceIsDescribedFromWhereTheAircraftIs(t *testing.T) {
	m, input := centreOverOttawa(cruising())

	record, ok := m.placeRecord(context.Background(), input, "cyow")
	require.True(t, ok)
	assert.Contains(t, record, "CYOW (Ottawa Macdonald-Cartier Intl) is 33 NM from the aircraft")
	assert.Contains(t, record, "bearing 239 true", "Ottawa is southwest of the aircraft")
	assert.Contains(t, record, "the aircraft is northeast of it")
	assert.Contains(t, record, "about 4 minutes at 480 knots groundspeed")

	// With a variation installed the bearing is given as magnetic too.
	m.magnetic = contract.DeclinationFunc(func(context.Context, float64, float64) (float64, bool, error) {
		return -13, true, nil
	})
	record, ok = m.placeRecord(context.Background(), input, "EPH")
	require.True(t, ok)
	assert.Contains(t, record, "EPH is 126 NM from the aircraft")
	assert.Contains(t, record, "magnetic)")

	m.magnetic = nil
	_, ok = m.placeRecord(context.Background(), input, "NOWHERE")
	assert.False(t, ok)

	unplaced := input
	unplaced.World.Ownship.LatitudeDeg, unplaced.World.Ownship.LongitudeDeg = 0, 0
	_, ok = m.placeRecord(context.Background(), unplaced, "CYOW")
	assert.False(t, ok, "an aircraft with no position")
}

// The record says which facility owns the airspace, whose else the aircraft is
// in, whether it is in the destination's terminal area, and who owns the
// airspace ten minutes ahead.
func TestTheAirspaceRecordSaysWhoOwnsTheSky(t *testing.T) {
	// West of 75.2 west is Montreal's and east of it Toronto's, and the
	// aircraft is heading east toward the boundary.
	ownship := cruising()
	ownship.LongitudeDeg = -75.6
	m, input := centreOverOttawa(ownship)
	m.plans = contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Destination: "CYOW"}, true, nil
	})
	m.airspace = contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
		if longitude < -75.2 {
			return contract.StationView{ID: "CZUL_CTR", Name: "MONTREAL CENTER", Role: contract.RoleCenter}, true, nil
		}
		return contract.StationView{ID: "CZOL_CTR", Name: "TORONTO CENTER", Role: contract.RoleCenter}, true, nil
	})
	m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "CZUL_CTR", Name: "MONTREAL CENTER"}}, nil
	})
	m.terminal = contract.TerminalAreasFunc(func(context.Context, string, float64, float64, float64) (bool, error) {
		return true, nil
	})

	record, ok := m.airspaceRecord(context.Background(), input)
	require.True(t, ok)
	assert.Contains(t, record, "the aircraft is in Montreal Center's airspace (CZUL_CTR)")
	assert.Contains(t, record, "ten minutes ahead on the present track it will be in Toronto Center's airspace (CZOL_CTR)")
	assert.Contains(t, record, "positions whose airspace contains it: Montreal Center (CZUL_CTR)")
	assert.Contains(t, record, "inside CYOW's terminal area: true")

	// With no source for the airspace, there is no record.
	bare, input := centreOverOttawa(cruising())
	_, ok = bare.airspaceRecord(context.Background(), input)
	assert.False(t, ok)

	unplaced := input
	unplaced.World.Ownship.LatitudeDeg, unplaced.World.Ownship.LongitudeDeg = 0, 0
	_, ok = m.airspaceRecord(context.Background(), unplaced)
	assert.False(t, ok, "an aircraft with no position")
}

// The aircraft record is what the radar display shows, with the published facts
// about its type.
func TestTheAircraftRecordIsWhatTheDisplayShows(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.wake = contract.WakeCategoriesFunc(func(_ context.Context, kind string) (contract.WakeCategory, bool) {
		if kind != "B738" {
			return "", false
		}
		return contract.WakeMedium, true
	})
	m.sizes = contract.AircraftSizesFunc(func(_ context.Context, kind string) (contract.AircraftSize, bool) {
		if kind != "B738" {
			return contract.AircraftSize{}, false
		}
		return contract.AircraftSize{WingspanFt: 117.5, Engine: "jet"}, true
	})
	ownship := cruising()
	ownship.Cockpit = &contract.Cockpit{
		TransponderMode: new(3), SelectedAltitudeFt: new(38000.0),
		SelectedHeadingDeg: new(90.0), BaroSettingInHg: new(29.92),
		WindDirectionDeg: new(250.0), WindSpeedKts: new(80.0), TemperatureC: new(-54.0),
	}
	input.World.Ownship = ownship

	record, ok := m.aircraftRecord(context.Background(), input)
	require.True(t, ok)
	assert.Contains(t, record, "pressure altitude 38000 ft")
	assert.Contains(t, record, "altitude 38000 ft MSL")
	assert.Contains(t, record, "groundspeed 480 knots")
	assert.Contains(t, record, "track 090 true")
	assert.Contains(t, record, "indicated airspeed 290 knots")
	assert.Contains(t, record, "squawking 1200")
	assert.Contains(t, record, "transponder on with altitude")
	assert.Contains(t, record, "selected altitude 38000 ft")
	assert.Contains(t, record, "selected heading 090")
	assert.Contains(t, record, "altimeter set to 29.92 inches")
	assert.Contains(t, record, "wind where it is flying 250 true at 80 knots")
	assert.Contains(t, record, "outside air temperature -54 C")
	assert.Contains(t, record, "type B738, wake category M, wingspan 118 ft")

	// A transponder mode with no word for it is left out rather than guessed.
	ownship.Cockpit.TransponderMode = new(9)
	record, ok = m.aircraftRecord(context.Background(), input)
	require.True(t, ok)
	assert.NotContains(t, record, "transponder ")

	// An aircraft that reports nothing else still has a record of its altitude,
	// speed and track.
	bare, input := centreOverOttawa(contract.AircraftState{LatitudeDeg: 45.6, LongitudeDeg: -75.0})
	record, ok = bare.aircraftRecord(context.Background(), input)
	require.True(t, ok)
	assert.Equal(t, "altitude 0 ft MSL, groundspeed 0 knots, track 000 true", record)
}

// Traffic within forty miles is listed nearest first, each relative to this
// aircraft. With none in range, the record says so.
func TestTrafficIsSaidRelativeToOneAnother(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.wake = contract.WakeCategoriesFunc(func(_ context.Context, kind string) (contract.WakeCategory, bool) {
		if kind != "B77W" {
			return "", false
		}
		return contract.WakeHeavy, true
	})
	input.World.Tracks = []contract.Track{
		// One is two miles north and ten thousand feet above, the other far out
		// of range.
		{ID: "near", Callsign: "DAL141", AircraftType: "B77W", LatitudeDeg: 45.63, LongitudeDeg: -75.0,
			AltitudeFtMSL: 48000, GroundspeedKts: 490, GroundTrackDeg: 90},
		{ID: "far", Callsign: "ACA2", AircraftType: "A333", LatitudeDeg: 40.0, LongitudeDeg: -75.0, AltitudeFtMSL: 30000},
	}

	record, ok := m.trafficRecord(context.Background(), input)
	require.True(t, ok)
	lines := splitLines(record)
	require.Len(t, lines, 1, "the one outside forty miles is not traffic")
	assert.Contains(t, lines[0], "DAL141, B77W, wake H")
	assert.Contains(t, lines[0], "NM to the north")
	assert.Contains(t, lines[0], "10000 ft above")
	assert.Contains(t, lines[0], "groundspeed 490 knots, track 090")

	// An aircraft on the ground is given no relative level.
	ground := input
	ground.World.Tracks = []contract.Track{{ID: "g", Callsign: "N123", OnGround: true,
		LatitudeDeg: 45.61, LongitudeDeg: -75.0}}
	record, ok = m.trafficRecord(context.Background(), ground)
	require.True(t, ok)
	assert.Contains(t, record, "on the ground")
	assert.NotContains(t, record, "ft above")

	// Traffic at the same level is said to be so rather than "0 ft", and a
	// target with no type is still listed.
	level := input
	level.World.Tracks = []contract.Track{
		{ID: "s", AircraftType: "C172", LatitudeDeg: 45.61, LongitudeDeg: -75.0, AltitudeFtMSL: 38000},
		{ID: "u", LatitudeDeg: 45.62, LongitudeDeg: -75.0, AltitudeFtMSL: 30000},
	}
	record, ok = m.trafficRecord(context.Background(), level)
	require.True(t, ok)
	assert.Contains(t, record, "at the same level")
	assert.Contains(t, record, "unknown type", "a target with no type")

	alone, input := centreOverOttawa(cruising())
	record, ok = alone.trafficRecord(context.Background(), input)
	require.True(t, ok)
	assert.Equal(t, "no traffic on radar within 40 NM", record)
}

// The flight record holds what was filed, the clearance on record and the level
// that stands.
func TestTheFlightRecordIsItsPaper(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.plans = contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{Origin: "KSEA", Destination: "CYOW", Route: "DCT YUL DCT EPH",
			CruiseAltitudeFt: 38000, AircraftICAO: "B738"}, true, nil
	})
	m.strips = &stripsHolding{strip: contract.Strip{FlightID: "flight-1", DestinationICAO: "CYOW",
		Route: "DCT YUL", DepartureProcedure: "SALMO6", AltitudeFt: 13000, SquawkCode: "1200"}}

	record, ok := m.flightRecord(context.Background(), input)
	require.True(t, ok)
	assert.Contains(t, record, "filed: KSEA to CYOW, route DCT YUL DCT EPH, cruise 38000 ft, type B738")
	assert.Contains(t, record, "clearance on record: to CYOW, route DCT YUL, departure SALMO6, altitude 13000 ft, squawk 1200")

	bare, input := centreOverOttawa(cruising())
	_, ok = bare.flightRecord(context.Background(), input)
	assert.False(t, ok, "nothing filed and nothing on the board")
}

// The position record is what this position itself has told the flight, not
// what other controllers decided.
func TestThePositionRecordIsWhatThisPositionDid(t *testing.T) {
	m, input := centreOverOttawa(cruising())

	record, ok := m.positionRecord(context.Background(), initialState(), input)
	require.True(t, ok)
	assert.Equal(t, "identified false", record)

	state := initialState()
	state.Identified = true
	state.Direct = "EPH"
	state.Arrival = "BOXUM7"
	state.DescendVia, state.DescendViaFt = true, 4000
	state.HandedTo, state.HandedFrequencyHz = "CYOW_APP", 124_300_000

	record, ok = m.positionRecord(context.Background(), state, input)
	require.True(t, ok)
	assert.Contains(t, record, "identified true")
	assert.Contains(t, record, "cleared direct EPH")
	assert.Contains(t, record, "cleared via the BOXUM7 arrival, descend via")
	assert.Contains(t, record, "handed to CYOW_APP on 124.300")

	// A descend-via clearance replaces the assigned level as where the aircraft
	// is going.
	descending := initialState()
	descending.DescendVia, descending.DescendViaFt = true, 6000
	assigned := initialState()
	assigned.Assigned = &Assignment{AltitudeFt: 24000}
	for name, what := range map[string]State{"descend via": descending, "assigned": assigned} {
		record, ok = m.positionRecord(context.Background(), what, input)
		require.True(t, ok, name)
		assert.Contains(t, record, "assigned ", name)
	}
}

// The conversation is read oldest first, and only where one is kept.
func TestTheConversationIsReadBack(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	asked := 0
	m.exchanges = contract.ExchangesFunc(func(_ context.Context, _ string, count int) ([]contract.Exchange, error) {
		asked = count
		return []contract.Exchange{
			{Pilot: "request flight level three eight zero", Controller: "TEST123, roger.", By: contract.RoleCenter},
			{Controller: "TEST123, contact Montreal Center.", By: contract.RoleCenter},
		}, nil
	})

	record, ok := m.conversationRecord(context.Background(), input, "5")
	require.True(t, ok)
	assert.Equal(t, "pilot: request flight level three eight zero / center: TEST123, roger.\n"+
		"center: TEST123, contact Montreal Center.", record)
	assert.Equal(t, 5, asked)

	// A count that is not a number asks for one exchange rather than none.
	_, ok = m.conversationRecord(context.Background(), input, "nonsense")
	require.True(t, ok)
	assert.Equal(t, 1, asked)

	empty, input := centreOverOttawa(cruising())
	empty.exchanges = contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
		return nil, nil
	})
	_, ok = empty.conversationRecord(context.Background(), input, "5")
	assert.False(t, ok, "nothing said yet")

	bare, input := centreOverOttawa(cruising())
	_, ok = bare.conversationRecord(context.Background(), input, "5")
	assert.False(t, ok, "no conversation port")
}

// An operator is given by its telephony name, and an unpublished designator
// gives nothing.
func TestAnOperatorIsCalledByItsTelephony(t *testing.T) {
	m, _ := centreOverOttawa(cruising())
	m.telephony = contract.TelephonyFunc(func(designator string) (string, bool) {
		if designator != "DAL" {
			return "", false
		}
		return "Delta", true
	})
	record, ok := m.operatorRecord(" dal ")
	require.True(t, ok)
	assert.Equal(t, "DAL is called Delta", record)

	_, ok = m.operatorRecord("ZZZ")
	assert.False(t, ok)
	_, ok = (&Module{}).operatorRecord("DAL")
	assert.False(t, ok, "no telephony port")
}

// The nearest fields are listed nearest first, with a direction where the
// console knows the field.
func TestTheNearestFieldsAreListedNearestFirst(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.nearby = contract.NearbyAirportsFunc(func(_ context.Context, _ geo.Point, withinNM float64) ([]contract.NearbyAirport, error) {
		return []contract.NearbyAirport{
			{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl", DistanceNM: 33},
			// This is outside the range the port was asked for, so a real port
			// would not return it. The tool lists whatever it is given.
			{ICAO: "CYYZ", Name: "Toronto Pearson Intl", DistanceNM: withinNM + 90},
		}, nil
	})

	record, ok := m.nearbyRecord(context.Background(), input)
	require.True(t, ok)
	lines := splitLines(record)
	require.Len(t, lines, 2)
	assert.Equal(t, "CYOW Ottawa Macdonald-Cartier Intl: 33 nautical miles southwest of the aircraft", lines[0],
		"a field the airport directory knows, with the direction")
	assert.Equal(t, "CYYZ Toronto Pearson Intl: 190 nautical miles", lines[1],
		"and one it does not, with no direction guessed")

	bare, input := centreOverOttawa(cruising())
	_, ok = bare.nearbyRecord(context.Background(), input)
	assert.False(t, ok, "no nearby port")
}

// A channel is given in megahertz to three decimals, as a radio displays it.
func TestAChannelIsSaidInMegahertz(t *testing.T) {
	assert.Equal(t, "124.300", mhz(124_300_000))
	assert.Equal(t, "118.075", mhz(118_075_000))
	assert.Equal(t, "121.900", mhz(contract.FrequencyHz(121_900_000)))
}

// The airport record combines every port that knows something about the field,
// runways included.
func TestAnAirportIsReadFromEveryPortThatKnowsIt(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{{Ident: "14L", LatitudeDeg: 45.30, LongitudeDeg: -75.65},
				{Ident: "32R", LatitudeDeg: 45.34, LongitudeDeg: -75.69}}, WidthFt: 150},
			{Ends: []contract.RunwayEnd{{Ident: "05", LatitudeDeg: 45.31, LongitudeDeg: -75.70},
				{Ident: "23", LatitudeDeg: 45.33, LongitudeDeg: -75.64}}},
			{Ends: []contract.RunwayEnd{{Ident: "05"}}},
		}}, true, nil
	})
	m.field = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "14L", DepartureFrequencyHz: 120_900_000}, true, nil
	})
	m.stations = contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYOW_TWR", Name: "OTTAWA TOWER", Role: contract.RoleTower, FrequencyHz: 118_700_000},
			{ID: "CYOW_GND", Name: "OTTAWA GROUND", Role: contract.RoleGround},
		}, nil
	})
	m.atis = contract.ATISFunc(func(context.Context, string) (contract.Broadcast, bool, error) {
		return contract.Broadcast{Facility: "CYOW", Letter: "C", FrequencyHz: 121_150_000}, true, nil
	})

	record, ok := m.airportRecord(context.Background(), input, "cyow")
	require.True(t, ok)
	lines := splitLines(record)
	require.NotEmpty(t, lines)
	assert.Equal(t, "CYOW: Ottawa Macdonald-Cartier Intl", lines[0])
	assert.Contains(t, record, "city Ottawa, country CAN, elevation 374 ft")
	assert.Contains(t, record, "runways, longest first: ", "longest first, and one with a width says it")
	assert.Contains(t, record, "150 ft wide")
	assert.Contains(t, record, "runway in use 14L, departure frequency 120.900")
	assert.Contains(t, record, "frequencies: Ottawa Tower (tower) 118.700",
		"a position published with no frequency is not offered")
	assert.NotContains(t, record, "Ottawa Ground")
	assert.Contains(t, record, "ATIS information C on 121.150")

	_, ok = m.airportRecord(context.Background(), input, "NOWHERE")
	assert.False(t, ok, "a field the dataset does not know")
}

// Localizers and minimum sector altitudes are read with courses in the unit the
// field publishes them in.
func TestALocalizerAndItsSectorAltitudesAreReadAsPublished(t *testing.T) {
	ottawa := contract.Airport{ICAO: "CYOW", Name: "Ottawa", LatitudeDeg: 45.32, LongitudeDeg: -75.67,
		MagneticVariationDeg: -13, MagneticVariationKnown: true,
		Localizers: []contract.Localizer{{Runway: "14L", Ident: "I-CYO", CourseTrueDeg: 137, FrequencyHz: 108_700_000}},
		SafeAltitudes: []contract.SafeAltitude{{Sectors: []contract.SafeSector{
			{AltitudeFt: 3000, FromBearingDeg: 130, RadiusNM: 10}}}}}

	m := &Module{airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if icao != "CYOW" {
			return contract.Airport{}, false, nil
		}
		return ottawa, true, nil
	})}
	input := contract.Input{World: contract.WorldView{Ownship: cruising()}}

	record, ok := m.airportRecord(context.Background(), input, "CYOW")
	require.True(t, ok)
	assert.Contains(t, record, "localizers: runway 14L I-CYO course 150 magnetic on 108.70",
		"the variation is subtracted, so the course is magnetic")
	assert.Contains(t, record, "minimum sector altitudes: 3000 ft from bearing 130 within 10 NM")
}

// The terrain record covers the ground under the aircraft and over the next
// three minutes of its present track.
func TestTheGroundIsReadUnderTheAircraftAndAheadOfIt(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.terrain = &flatGround{altitude: 5400, basis: contract.TerrainMesh}

	record, ok := m.terrainRecord(context.Background(), input)
	require.True(t, ok)
	assert.Contains(t, record, "highest ground under the aircraft: 5400 ft")
	assert.Contains(t, record, "lowest altitude a controller may assign under the aircraft: 5400 ft")
	assert.Contains(t, record, "highest ground over the next three minutes: 5400 ft")

	// Grid terrain gives the lowest altitude that may be assigned, and says
	// nothing about the ground itself.
	grid, input := centreOverOttawa(cruising())
	grid.terrain = &flatGround{altitude: 19400, basis: contract.TerrainGrid}
	record, ok = grid.terrainRecord(context.Background(), input)
	require.True(t, ok)
	assert.NotContains(t, record, "highest ground", "the grid is not the ground")
	assert.Contains(t, record, "lowest altitude a controller may assign")

	// A terrain error or an aircraft with no position gives no record.
	failed, input := centreOverOttawa(cruising())
	failed.terrain = &flatGround{err: assert.AnError}
	_, ok = failed.terrainRecord(context.Background(), input)
	assert.False(t, ok)

	blank, input := centreOverOttawa(cruising())
	input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg = 0, 0
	_, ok = blank.terrainRecord(context.Background(), input)
	assert.False(t, ok, "an aircraft with no position")
}

// Every tool is a source of data rather than a question, and names the port it
// reads. The terrain tool is offered only where there is terrain data.
func TestEveryOpenToolIsASourceOfData(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	names := func(module *Module) []string {
		var offered []string
		for _, tool := range module.tools(context.Background(), initialState(), input) {
			offered = append(offered, tool.Name)
		}
		return offered
	}

	offered := names(m)
	assert.Contains(t, offered, "airport")
	assert.Contains(t, offered, "procedures")
	assert.Contains(t, offered, "place")
	assert.NotContains(t, offered, "terrain", "no ground port, no tool")

	m.terrain = &flatGround{altitude: 5400, basis: contract.TerrainMesh}
	assert.Contains(t, names(m), "terrain")
}

// stripsHolding is a board with one clearance on it.
type stripsHolding struct{ strip contract.Strip }

func (s *stripsHolding) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (s *stripsHolding) Withdraw(context.Context, string, string) error     { return nil }
func (s *stripsHolding) Strip(context.Context, string) (contract.Strip, bool, error) {
	return s.strip, s.strip.FlightID != "", nil
}

func splitLines(record string) []string {
	var lines []string
	for line := range strings.SplitSeq(record, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
