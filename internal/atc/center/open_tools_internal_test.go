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

// The open tier's tools, one per source of data rather than one per question
// (docs/architecture/lookups.md). Each returns the whole record decoded and
// labelled, for the model to find its answer in and work out the rest; the
// check on the sentence is unchanged, because every number it says still has to
// be one a tool returned.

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

// flatGround is the ground: one height everywhere it is asked, on whichever
// basis this test asks for.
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

// A tool answers with the record and says so; where there is no record it
// answers nothing rather than an empty string the model would read as an
// answer.
func TestAProcedureIsListedOrDescribed(t *testing.T) {
	m, _ := centreOverOttawa(cruising())

	listed, ok := m.proceduresRecord(context.Background(), "CYOW", "arrivals", "")
	require.True(t, ok)
	assert.Equal(t, "CYOW arrivals: BOXUM7", listed)

	// Only the kind asked for: a departure is not an arrival.
	_, ok = m.proceduresRecord(context.Background(), "CYOW", "arrivals", "OTTDW1")
	assert.False(t, ok)
	listed, ok = m.proceduresRecord(context.Background(), "CYOW", "departures", "")
	require.True(t, ok)
	assert.Equal(t, "CYOW departures: OTTDW1", listed)

	// An approach is named the way it is called, with the runway it serves.
	listed, ok = m.proceduresRecord(context.Background(), "CYOW", "approaches", "")
	require.True(t, ok)
	assert.Contains(t, listed, "runway 14L")

	// One procedure by name is its whole record: its runways and every fix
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

// Where a point is from the aircraft: the distance, the bearing true and
// magnetic, which side of it the aircraft is, and how long at the groundspeed.
func TestAPlaceIsDescribedFromWhereTheAircraftIs(t *testing.T) {
	m, input := centreOverOttawa(cruising())

	record, ok := m.placeRecord(context.Background(), input, "cyow")
	require.True(t, ok)
	assert.Contains(t, record, "CYOW (Ottawa Macdonald-Cartier Intl) is 33 NM from the aircraft")
	assert.Contains(t, record, "bearing 239 true", "Ottawa is southwest of the aircraft")
	assert.Contains(t, record, "the aircraft is northeast of it")
	assert.Contains(t, record, "about 4 minutes at 480 knots groundspeed")

	// With a variation installed the bearing is magnetic as well.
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

// Which facility owns the sky, who else's airspace it is in, whether it is in
// the destination's terminal area, and who owns the sky ten minutes ahead.
func TestTheAirspaceRecordSaysWhoOwnsTheSky(t *testing.T) {
	// West of 75.2 west is Montreal's and east of it Toronto's, and the
	// aircraft is heading east into the boundary.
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

	// With nothing that knows the airspace, there is no record.
	bare, input := centreOverOttawa(cruising())
	_, ok = bare.airspaceRecord(context.Background(), input)
	assert.False(t, ok)

	unplaced := input
	unplaced.World.Ownship.LatitudeDeg, unplaced.World.Ownship.LongitudeDeg = 0, 0
	_, ok = m.airspaceRecord(context.Background(), unplaced)
	assert.False(t, ok, "an aircraft with no position")
}

// What the radar display shows about the aircraft itself, with the published
// facts about its type read alongside it.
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

	// An aircraft with nothing reported still has a record: where it is.
	bare, input := centreOverOttawa(contract.AircraftState{LatitudeDeg: 45.6, LongitudeDeg: -75.0})
	record, ok = bare.aircraftRecord(context.Background(), input)
	require.True(t, ok)
	assert.Equal(t, "altitude 0 ft MSL, groundspeed 0 knots, track 000 true", record)
}

// Traffic within forty miles, nearest first, each said relative to this
// aircraft. Beyond it, and with nothing at all, the record says so.
func TestTrafficIsSaidRelativeToOneAnother(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.wake = contract.WakeCategoriesFunc(func(_ context.Context, kind string) (contract.WakeCategory, bool) {
		if kind != "B77W" {
			return "", false
		}
		return contract.WakeHeavy, true
	})
	input.World.Tracks = []contract.Track{
		// Two miles north, ten thousand above, and one far outside.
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

	// An aircraft on the ground has no level relative to anybody.
	ground := input
	ground.World.Tracks = []contract.Track{{ID: "g", Callsign: "N123", OnGround: true,
		LatitudeDeg: 45.61, LongitudeDeg: -75.0}}
	record, ok = m.trafficRecord(context.Background(), ground)
	require.True(t, ok)
	assert.Contains(t, record, "on the ground")
	assert.NotContains(t, record, "ft above")

	// At the same level says so rather than quoting a zero, and a target with
	// no type is one rather than a blank.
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

// The flight's paper: what was filed, the clearance on record, and the level
// standing.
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

// What this position has recorded about the flight, which is what it repeats
// back rather than what anybody else decided.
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

	// Descend via is where the aircraft is going, whatever level stood before.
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

// The conversation, oldest first, and only where somebody has kept one.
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

// An operator's radio name, and nothing for a designator nobody publishes.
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

// The fields nearest the aircraft, nearest first, and which way they are —
// where the console knows enough about the field to say it.
func TestTheNearestFieldsAreListedNearestFirst(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.nearby = contract.NearbyAirportsFunc(func(_ context.Context, _ geo.Point, withinNM float64) ([]contract.NearbyAirport, error) {
		return []contract.NearbyAirport{
			{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl", DistanceNM: 33},
			// Further than the port was asked, so a real one would not send
			// it; the tool lists what it is given and says which way each is.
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

// A channel is said in megahertz, three decimals, because that is what is on
// the radio face.
func TestAChannelIsSaidInMegahertz(t *testing.T) {
	assert.Equal(t, "124.300", mhz(124_300_000))
	assert.Equal(t, "118.075", mhz(118_075_000))
	assert.Equal(t, "121.900", mhz(contract.FrequencyHz(121_900_000)))
}

// Everything the console knows about one airport, from every port that knows
// something about it. Asked how long Boston's longest runway is, Center had
// eight tools and none could see a runway.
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

// A field with localizers and minimum sector altitudes says them, in the unit
// the field publishes the course in.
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

// The ground under the aircraft, and over the next three minutes of its
// present track.
func TestTheGroundIsReadUnderTheAircraftAndAheadOfIt(t *testing.T) {
	m, input := centreOverOttawa(cruising())
	m.terrain = &flatGround{altitude: 5400, basis: contract.TerrainMesh}

	record, ok := m.terrainRecord(context.Background(), input)
	require.True(t, ok)
	assert.Contains(t, record, "highest ground under the aircraft: 5400 ft")
	assert.Contains(t, record, "lowest altitude a controller may assign under the aircraft: 5400 ft")
	assert.Contains(t, record, "highest ground over the next three minutes: 5400 ft")

	// A grid answers an altitude to fly and says nothing about the ground.
	grid, input := centreOverOttawa(cruising())
	grid.terrain = &flatGround{altitude: 19400, basis: contract.TerrainGrid}
	record, ok = grid.terrainRecord(context.Background(), input)
	require.True(t, ok)
	assert.NotContains(t, record, "highest ground", "the grid is not the ground")
	assert.Contains(t, record, "lowest altitude a controller may assign")

	// Nothing known, or no port, or no position: no record.
	failed, input := centreOverOttawa(cruising())
	failed.terrain = &flatGround{err: assert.AnError}
	_, ok = failed.terrainRecord(context.Background(), input)
	assert.False(t, ok)

	blank, input := centreOverOttawa(cruising())
	input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg = 0, 0
	_, ok = blank.terrainRecord(context.Background(), input)
	assert.False(t, ok, "an aircraft with no position")
}

// Every tool is a source of data rather than a question, and each names the
// port it reads. The terrain tool is only offered where there is ground to ask.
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
