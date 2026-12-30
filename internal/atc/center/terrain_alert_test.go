package center_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// scene is an aircraft bound for Sherbrooke, which has no tower, so only this
// centre can warn it.
type scene struct {
	terrain contract.Terrain
	country string
	// weather is Sherbrooke's report, and runway is whether its diagram is
	// held.
	weather *contract.Observation
	runway  bool
	levels  contract.Levels
	// nearest is the field nearest the aircraft, where that is not its
	// destination, and strip is that field's diagram.
	nearest string
	strip   contract.Surface
	turns   []judgementStub
	verdict readbackVerdict
}

// along is Sherbrooke's only runway, 09 toward 27, with its threshold at 70 west.
var along = contract.Surface{AirportID: "CYSC", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
	{Ident: "09", LatitudeDeg: 45.5, LongitudeDeg: -70}, {Ident: "27", LatitudeDeg: 45.5, LongitudeDeg: -69.97}}, WidthFt: 150}}}

func (s *scene) fly(t *testing.T, world contract.WorldView) *scenario.Harness {
	t.Helper()
	field := sherbrooke
	field.ElevationFt = 2000
	deps := center.Dependencies{
		Model:   &speaking{readback: s.verdict, turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, s.turns...)},
		Terrain: s.terrain, Levels: s.levels,
		Airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYOW", Callsign: "TEST123", IFR: true, DestinationICAO: "CYSC", Route: plainRoute,
			AltitudeFt: int(world.Ownship.AltitudeFtMSL), CruiseAltitudeFt: int(world.Ownship.AltitudeFtMSL),
			ClearanceID: "cx-1", IssuedBy: "CYOW_DEL",
		}},
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			if icao == s.nearest && icao != "" {
				end := s.strip.Runways[0].Ends[0]
				return contract.Airport{ICAO: icao, LatitudeDeg: end.LatitudeDeg, LongitudeDeg: end.LongitudeDeg, ElevationFt: 2000}, true, nil
			}
			return field, icao == "CYSC", nil
		}),
		Nearby: contract.NearbyAirportsFunc(func(context.Context, geo.Point, float64) ([]contract.NearbyAirport, error) {
			if s.nearest == "" {
				return nil, nil
			}
			return []contract.NearbyAirport{{ICAO: s.nearest}}, nil
		}),
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := eastboundFixes[strings.ToUpper(ident)]
			return fix, found, nil
		}),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, icao string) (contract.Surface, bool, error) {
			if icao == s.nearest {
				return s.strip, s.runway, nil
			}
			return along, icao == "CYSC" && s.runway, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, icao string) (contract.Observation, bool, error) {
			if s.weather == nil || icao != "CYSC" {
				return contract.Observation{}, false, nil
			}
			return *s.weather, true, nil
		}),
	}
	h, err := scenario.New(center.New(deps))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel, Country: s.country})
	h.Tune(centreChannel).World(world)
	_, err = h.Pilot(context.Background(), "montreal center, test one two three")
	require.NoError(t, err)
	return h
}

// sinking is the aircraft coming down at a rate.
func sinking(longitude, altitudeFt, fpm float64) contract.WorldView {
	world := flying(longitude, altitudeFt, 90)
	world.Ownship.VerticalSpeedFpm = -fpm
	return world
}

// peak is ground at five thousand feet, with its minimum at six, from a
// longitude eastward as far as the route goes.
func peak() *hills { return ridge(-74, -70.5, 6000) }

func reported(hPa, inHg float64) *contract.Observation {
	observation := &contract.Observation{ObservedAt: scenarioStart(), AltimeterUnit: contract.PressureHPa, AltimeterHPa: hPa}
	if inHg > 0 {
		observation.AltimeterUnit, observation.AltimeterInHg = contract.PressureInHg, inHg
	}
	return observation
}

// An aircraft on its published route is warned and told to check its altitude,
// in the wording of the country the station is in.
func TestAnAircraftSinkingTowardTheGroundIsWarned(t *testing.T) {
	for name, want := range map[string]struct {
		country string
		weather *contract.Observation
		says    string
	}{
		"FAA":              {"USA United States", reported(0, 30.12), "TEST123, low altitude alert, check your altitude immediately."},
		"unknown":          {"", reported(0, 30.12), "TEST123, low altitude alert, check your altitude immediately."},
		"Canada":           {"CAN Canada", reported(0, 30.12), "TEST123, low altitude alert, verify your altitude immediately, Sherbrooke altimeter three zero one two."},
		"Canada, no METAR": {"CAN Canada", nil, "TEST123, low altitude alert, verify your altitude immediately."},
		"ICAO":             {"CHN China", reported(1013, 0), "TEST123, low altitude warning, check your altitude immediately, QNH is one zero one three."},
		"UK":               {"GBR United Kingdom", reported(1013, 0), "TEST123, terrain alert, check your altitude, QNH one zero one three."},
	} {
		h := (&scene{terrain: peak(), country: want.country, weather: want.weather}).fly(t, flying(-71.5, 9000, 90))
		transmission := observed(t, h, sinking(-71.4, 6000, 2000))
		require.NotNil(t, transmission, name)
		assert.Equal(t, want.says, transmission.Text, name)
		assert.Equal(t, contract.CategorySafetyAlert, transmission.Category)
		assert.False(t, transmission.RequiresReadback, name)
		assert.Empty(t, transmission.Elements, name)
	}
}

// An aircraft this position cleared direct is told to climb to a level that
// clears the way it is going, which becomes its assigned level.
func TestAnAircraftOnADirectIsToldToClimb(t *testing.T) {
	for name, want := range map[string]struct {
		country string
		weather *contract.Observation
		says    string
	}{
		"FAA":    {"USA United States", reported(0, 30.12), "TEST123, low altitude alert, check your altitude immediately, the minimum IFR altitude in your area is six thousand, climb and maintain six thousand."},
		"Canada": {"CAN Canada", reported(0, 30.12), "TEST123, terrain warning, immediate safe altitude six thousand."},
		"ICAO":   {"CHN China", reported(1013, 0), "TEST123, terrain alert, climb to six thousand feet, QNH one zero one three."},
		"UK":     {"GBR United Kingdom", reported(1013, 0), "TEST123, terrain alert, climb to altitude six thousand feet, QNH one zero one three."},
	} {
		h := (&scene{terrain: peak(), country: want.country, weather: want.weather, turns: []judgementStub{wanting("EASTC")}}).
			fly(t, flying(-72.1, 9000, 90))
		asked(t, h, "request direct EASTC")
		transmission := observed(t, h, sinking(-72, 5500, 1000))
		require.NotNil(t, transmission, name)
		assert.Equal(t, want.says, transmission.Text, name)
		assert.True(t, transmission.RequiresReadback, name)
		assert.Equal(t, []contract.Element{contract.Climb(contract.FeetOf(6000))}, transmission.Elements, name)
		state := centerState(t, h)
		assert.Equal(t, 6000, state.Assigned.AltitudeFt, name)
		assert.False(t, state.Assigned.ReadBack, name)
	}
}

// The aircraft is on another controller's heading, level below the minimum,
// with higher ground ahead.
func TestAnAircraftTooLowOnAVectorIsToldToClimb(t *testing.T) {
	vectored := flying(-73, 5200, 270)
	h := over(t, ridge(-73.3, -73.02, 6000), plainRoute, nil, vectored)
	require.NotNil(t, centerState(t, h).OnVector)
	assert.Contains(t, said(t, h, vectored), "climb and maintain six thousand.")
}

// The climb is said as a level to a pilot already above the minimum and falling
// through it, never as one under them.
func TestTheClimbIsNeverToALevelBelowTheAircraft(t *testing.T) {
	h := (&scene{terrain: peak(), turns: []judgementStub{wanting("EASTC")}}).fly(t, flying(-72.5, 9000, 90))
	asked(t, h, "request direct EASTC")
	assert.Contains(t, said(t, h, sinking(-72.4, 7200, 4000)), "climb and maintain eight thousand.")
}

// An aircraft in an emergency decides its own altitude and may have no engines,
// so it is warned but not told to climb.
func TestAnEmergencyIsWarnedAndNotToldToClimb(t *testing.T) {
	h := (&scene{terrain: peak(), country: "CAN Canada", turns: []judgementStub{{Intent: "distress", Confidence: 0.95,
		Slots: map[string]string{"problem": "engine failure", "airport": "CYSC"}}}}).fly(t, flying(-71.5, 9000, 90))
	_, err := h.Pilot(context.Background(), "mayday mayday mayday, engine failure, landing Charlie Yankee Sierra Charlie")
	require.NoError(t, err)
	if state := centerState(t, h); assert.NotNil(t, state.Emergency) && state.Emergency.Airport == "" {
		t.Fatal("not going anywhere")
	}
	transmission := observed(t, h, sinking(-71.4, 6000, 2000))
	require.NotNil(t, transmission)
	assert.Equal(t, "TEST123, low altitude alert, verify your altitude immediately, the minimum IFR altitude is six thousand.",
		transmission.Text)
	assert.Empty(t, transmission.Elements)
}

// The alert is said once until the aircraft is clear of the ground, and once
// more if the cockpit never played it.
func TestTheAlertIsSaidOnceUntilClear(t *testing.T) {
	low, above := sinking(-71.4, 6000, 2000), flying(-71.4, 9000, 90)
	h := (&scene{terrain: peak()}).fly(t, above)
	first := observed(t, h, low)
	require.NotNil(t, first)
	assert.NotContains(t, said(t, h, low), "altitude alert", "once")

	assert.NotContains(t, said(t, h, above), "altitude alert")
	assert.Nil(t, centerState(t, h).TerrainAlert)
	again := observed(t, h, low)
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "low altitude alert", "and again after being clear")

	undelivered := func(transmission *contract.Transmission) {
		_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: transmission.ID, Reason: "no audio"})
		require.NoError(t, err)
	}
	undelivered(again)
	resent := observed(t, h, low)
	require.NotNil(t, resent)
	assert.Contains(t, resent.Text, "low altitude alert", "once more")
	undelivered(resent)
	assert.NotContains(t, said(t, h, low), "altitude alert", "and not on every report")
}

// Two that did not play are followed by one every 30 seconds, in turn. One that plays ends it.
func TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead(t *testing.T) {
	for name, climbs := range map[string]bool{"told to climb": true, "told to check it": false} {
		t.Run(name, func(t *testing.T) {
			h, from := (&scene{terrain: peak()}).fly(t, flying(-71.4, 9000, 90)), sinking(-71.4, 6000, 2000)
			if climbs {
				h, from = (&scene{terrain: peak(), turns: []judgementStub{wanting("EASTC")}}).fly(t, flying(-72.5, 9000, 90)), sinking(-72.4, 5500, 1000)
				asked(t, h, "request direct EASTC")
			}
			var at []int
			for second := 0; second <= 90; second += 5 {
				alert := observed(t, h.Advance(5*time.Second), from)
				if alert == nil || !strings.Contains(alert.Text, "altitude alert") {
					continue
				}
				at = append(at, second)
				assert.Equal(t, climbs, strings.Contains(alert.Text, "climb and maintain"))
				assert.Equal(t, len(at) <= 2, alert.Category == contract.CategorySafetyAlert, "at %d s", second)
				assert.Equal(t, len(at) <= 2, alert.StaleAt.IsZero(), "at %d s", second)
				if len(at) < 4 {
					_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: alert.ID, Reason: "no audio"})
					require.NoError(t, err)
				}
			}
			assert.Equal(t, []int{0, 5, 35, 65}, at)
		})
	}
}

// The alert is said only to an aircraft on this frequency.
func TestNoAlertToAnAircraftOffTheFrequency(t *testing.T) {
	h := (&scene{terrain: peak()}).fly(t, flying(-71.4, 9000, 90))
	h.Tune(terminalChannel)
	assert.NotContains(t, said(t, h, sinking(-71.4, 6000, 2000)), "alert")
}

// Whatever the pilot says next is the answer to the alert, and gets no reply.
func TestTheAnswerToTheAlertIsTakenInSilence(t *testing.T) {
	for _, intent := range []string{"readback", "off_procedure"} {
		h := (&scene{terrain: peak(), turns: []judgementStub{{Intent: intent, Confidence: 0.95}}}).fly(t, flying(-71.4, 9000, 90))
		require.NotNil(t, observed(t, h, sinking(-71.4, 6000, 2000)))
		answer, err := h.Pilot(context.Background(), "checking altitude, test one two three")
		require.NoError(t, err)
		assert.Nil(t, answer.Transmission, intent)
		assert.True(t, centerState(t, h).TerrainAlert.Answered)
	}
}

// The climb is an instruction, and reading it back settles it.
func TestTheClimbIsReadBack(t *testing.T) {
	h := (&scene{terrain: peak(), turns: []judgementStub{wanting("EASTC"), {Intent: "readback", Confidence: 0.95}}}).
		fly(t, flying(-72.5, 9000, 90))
	asked(t, h, "request direct EASTC")
	require.NotNil(t, observed(t, h, sinking(-72.4, 5500, 1000)))
	answer, err := h.Pilot(context.Background(), "climbing six thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, answer.Transmission)
	assert.True(t, centerState(t, h).Assigned.ReadBack)

	h = (&scene{terrain: peak(), verdict: readBackWrongly("altitude", "6000", "8000"),
		turns: []judgementStub{wanting("EASTC"), {Intent: "readback", Confidence: 0.95}}}).fly(t, flying(-72.5, 9000, 90))
	asked(t, h, "request direct EASTC")
	require.NotNil(t, observed(t, h, sinking(-72.4, 5500, 1000)))
	assert.Equal(t, "TEST123, negative. climb and maintain six thousand.", asked(t, h, "climbing eight thousand").Text)
}

// A descent about to level off at its assigned level is not one into the
// ground.
func TestADescentStoppingAboveTheGroundIsNotAlerted(t *testing.T) {
	h := (&scene{terrain: peak(), turns: []judgementStub{requesting("7000")}}).fly(t, flying(-72.5, 9000, 90))
	asked(t, h, "request seven thousand")
	assert.Empty(t, said(t, h, sinking(-72.4, 7300, 4000)))
}

// Landing at a field with no tower, or taking off from one, with ground beside
// the final a little above the runway, raises no alert.
func TestLandingAndDepartingAFieldWithNoTowerIsNotAlerted(t *testing.T) {
	// The cell on the final stands at 2,700 feet, and the runway at 2,000.
	terrain := ridge(-70.2, -69.9, 3700)
	final := func(miles, altitudeFt, fpm float64) contract.WorldView {
		world := sinking(-70-miles/42.06, altitudeFt, fpm)
		world.Ownship.GroundspeedKts = 130
		return world
	}
	landing := (&scene{terrain: terrain, runway: true}).fly(t, flying(-70.6, 5000, 90))
	for miles := 7.0; miles > 0.2; miles -= 0.2 {
		assert.NotContains(t, said(t, landing, final(miles, 2000+318*miles, 690)), "alert", "%.1f miles out", miles)
	}

	departing := (&scene{terrain: terrain, runway: true}).fly(t, flying(-70.6, 5000, 90))
	for miles := 0.0; miles < 8; miles += 0.5 {
		climbing := flying(-69.97+miles/42.06, 2050+250*miles, 90)
		climbing.Ownship.GroundspeedKts, climbing.Ownship.VerticalSpeedFpm = 140, 600
		assert.NotContains(t, said(t, departing, climbing), "alert", "%.1f miles off", miles)
	}

	// Without the diagram no alert is said near the field at all.
	unmapped := (&scene{terrain: terrain}).fly(t, flying(-70.6, 5000, 90))
	assert.NotContains(t, said(t, unmapped, final(2, 2636, 690)), "alert")

	// Diving at the ground five miles short of the same runway is still
	// alerted.
	short := (&scene{terrain: terrain, runway: true}).fly(t, flying(-70.6, 5000, 90))
	assert.Contains(t, said(t, short, final(5, 3000, 2500)), "low altitude alert")
}

// A pilot may land at a field they did not file, so the nearest field is
// checked as well as the destination.
func TestLandingAtAFieldNobodyFiledIsNotAlerted(t *testing.T) {
	terrain := ridge(-72.2, -71.9, 3700)
	strip := contract.Surface{AirportID: "CSTR", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
		{Ident: "09", LatitudeDeg: 45.5, LongitudeDeg: -72}, {Ident: "27", LatitudeDeg: 45.5, LongitudeDeg: -71.98}}, WidthFt: 75}}}
	fly := func(diagram bool) *scenario.Harness {
		return (&scene{terrain: terrain, nearest: "CSTR", strip: strip, runway: diagram}).fly(t, flying(-72.6, 5000, 90))
	}
	final := func(miles float64) contract.WorldView {
		world := sinking(-72-miles/42.06, 2000+318*miles, 690)
		world.Ownship.GroundspeedKts = 130
		return world
	}
	h := fly(true)
	for miles := 4.8; miles > 0.2; miles -= 0.2 {
		assert.NotContains(t, said(t, h, final(miles)), "alert", "%.1f miles out", miles)
	}
	dive := final(8)
	dive.Ownship.AltitudeFtMSL, dive.Ownship.VerticalSpeedFpm = 3100, -2500
	assert.Contains(t, said(t, fly(true), dive), "low altitude alert", "not yet landing anywhere")
	assert.Contains(t, said(t, fly(false), dive), "low altitude alert", "a field with no diagram hides nothing from that far")
	assert.NotContains(t, said(t, fly(false), final(2)), "alert")
}

// Of two parallel runways, the one that counts is the one the aircraft is lined
// up with, even when the other is listed first and has its threshold further
// on.
func TestLandingOnOneOfTwoParallelsIsNotAlerted(t *testing.T) {
	const mile = 1 / 42.06
	strip := contract.Surface{AirportID: "CSTR", Runways: []contract.Runway{
		{Ends: []contract.RunwayEnd{{Ident: "09L", LatitudeDeg: 45.5 + 0.8/60, LongitudeDeg: -72 + 0.9*mile},
			{Ident: "27R", LatitudeDeg: 45.5 + 0.8/60, LongitudeDeg: -72 + 2.2*mile}}},
		{Ends: []contract.RunwayEnd{{Ident: "09R", LatitudeDeg: 45.5, LongitudeDeg: -72}, {Ident: "27L", LatitudeDeg: 45.5, LongitudeDeg: -72 + 1.3*mile}}},
	}}
	h := (&scene{terrain: ridge(-73, -71, 3000), nearest: "CSTR", strip: strip, runway: true}).fly(t, flying(-72.6, 5000, 90))
	for miles := 3.0; miles > 0; miles -= 0.1 {
		world := sinking(-72-miles*mile, 2050+318*miles, 690)
		world.Ownship.GroundspeedKts = 130
		assert.NotContains(t, said(t, h, world), "alert", "%.1f miles out", miles)
	}
}

// When two alerts are due on one report, the ground comes first and the traffic
// on the next report.
func TestTheGroundIsSaidBeforeTheTraffic(t *testing.T) {
	h := (&scene{terrain: peak(), levels: newLevelBook()}).fly(t, flying(-71.5, 9000, 90))
	low := participant(sinking(-71.4, 6000, 2000), "oncoming", 90, 8, 6000, 270, 450)
	assert.Contains(t, said(t, h, low), "low altitude alert")
	assert.Contains(t, said(t, h, low), "traffic alert")
}

// No descent is given while the aircraft is being told it is too low.
func TestNoDescentIsGivenRightAfterTheAlert(t *testing.T) {
	low := flying(-71.5, 14000, 90)
	low.Ownship.VerticalSpeedFpm = -6000
	terrain := ridge(-74, -71.2, 12000)
	control := over(t, flat(), plainRoute, nil, flying(-73.6, 14000, 90))
	require.Contains(t, said(t, control, low), "descend and maintain", "due here")

	h := over(t, terrain, plainRoute, nil, flying(-73.6, 14000, 90))
	assert.Contains(t, said(t, h, low), "low altitude alert")
	assert.NotContains(t, said(t, h, low), "descend")
}

// Nor is the rest of a descent that traffic was holding up.
func TestALevelOwedWaitsForTheAlert(t *testing.T) {
	fly := func(terrain contract.Terrain) string {
		h := over(t, terrain, plainRoute, newLevelBook(), flying(-73.6, 14000, 90), requesting("11000"))
		h.World(participant(flying(-73.6, 14000, 90), "below", 90, 4, 11000, 90, 440))
		require.Contains(t, asked(t, h, "request one one thousand").Text, "due traffic")
		low := flying(-73.5, 12700, 90)
		low.Ownship.VerticalSpeedFpm = -6000
		said(t, h, participant(low, "below", 90, 4, 11000, 90, 440))
		return said(t, h, low)
	}
	assert.Equal(t, "TEST123, descend and maintain one one thousand.", fly(flat()))
	assert.Empty(t, fly(ridge(-74, -73, 12000)))
}

// Terrain is checked only on position reports, so a runway change raises no
// alert.
func TestOnlyAPositionReportIsLookedAt(t *testing.T) {
	h := (&scene{terrain: peak()}).fly(t, flying(-71.5, 9000, 90))
	h.World(sinking(-71.4, 6000, 2000))
	result, err := h.WorldChanged(context.Background(), contract.WorldRunwayChanged, "06")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "alert")
	}
	assert.Nil(t, centerState(t, h).TerrainAlert)
}

// A flight level is flown on the standard setting, so on a day of low pressure
// the aircraft is nearer the ground than the level reads.
func TestAFlightLevelIsMeasuredFromTheSea(t *testing.T) {
	request := func(pressureFt float64) string {
		world := flying(-73.6, 25000, 90)
		world.Ownship.PressureAltitudeFt, world.Ownship.PressureAltitudeKnown = pressureFt, true
		h := over(t, ridge(-73.2, -72.8, 20800), plainRoute, nil, world, wanting("EASTC"), requesting("19000"))
		asked(t, h, "request direct EASTC")
		return asked(t, h, "request flight level one nine zero").Text
	}
	assert.Contains(t, request(25000), "descend and maintain flight level two one zero")
	assert.Contains(t, request(25900), "descend and maintain flight level two three zero", "flight level two one zero is 20,100 feet up")
}

// A partial level given with "unable, descend and maintain" carries its
// element, which is what moves an aircraft the console flies. This holds
// whether terrain or traffic limits the descent.
func TestALevelShortOfTheOneAskedForCarriesItsElement(t *testing.T) {
	h := over(t, ridge(-73.2, -72.8, 13400), plainRoute, nil, flying(-73.6, 23000, 90), wanting("EASTC"), requesting("11000"))
	asked(t, h, "request direct EASTC")
	short := asked(t, h, "request one one thousand")
	require.Contains(t, short.Text, "due terrain")
	assert.Equal(t, []contract.Element{contract.Descend(contract.FeetOf(15000))}, short.Elements)

	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "ac21", AltitudeFt: 40000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour)}))
	h = separating(t, book, requesting("40000"))
	h.World(climbing(participant(westbound(13000), "ac21", 270, 4, 20000, 270, 400)))
	_, err := h.Pilot(context.Background(), "montreal center, one three thousand")
	require.NoError(t, err)
	short = asked(t, h, "request flight level four zero zero")
	require.Contains(t, short.Text, "due traffic")
	assert.Equal(t, []contract.Element{contract.Climb(contract.FlightLevelOf(380))}, short.Elements)
}

// The alert is said wholly in the pilot's own language.
func TestTheAlertIsSaidInThePilotsLanguage(t *testing.T) {
	for language, words := range map[contract.Language]string{
		"es": "terreno", "fr": "relief", "it": "terreno"} {
		h := (&scene{terrain: peak(), country: "GBR United Kingdom", weather: reported(1013, 0)}).fly(t, flying(-71.5, 9000, 90))
		h.Speaking(language)
		transmission := observed(t, h, sinking(-71.4, 6000, 2000))
		require.NotNil(t, transmission)
		assert.Contains(t, transmission.Spoken, words)
		assert.Contains(t, transmission.Text, "terrain alert, check your altitude")
	}
}

// Terrain is not queried for an aircraft at cruise.
func TestNoGroundIsAskedAboutAtCruise(t *testing.T) {
	terrain := ridge(-74, -71, 29000)
	h := over(t, terrain, plainRoute, nil, flying(-73.6, 37000, 90))
	said(t, h, flying(-73.5, 37000, 90))
	assert.Zero(t, terrain.asked+terrain.looked)
}

// Over unknown or flat ground, a flight that triggers the other alerts hears
// exactly what it would without terrain.
func TestFlatAndUnknownGroundAlertNobody(t *testing.T) {
	fly := func(terrain contract.Terrain) []*contract.Transmission {
		h := (&scene{terrain: terrain, levels: newLevelBook(), runway: true, country: "CAN Canada", weather: reported(0, 30.12),
			turns: []judgementStub{wanting("EASTC")}}).fly(t, flying(-72.5, 9000, 90))
		direct := asked(t, h, "request direct EASTC")
		return []*contract.Transmission{&direct,
			observed(t, h, sinking(-72.4, 8000, 2000)),
			observed(t, h, participant(sinking(-72.3, 6000, 2000), "oncoming", 90, 8, 6000, 270, 450)),
			observed(t, h, participant(sinking(-72.2, 6000, 2000), "oncoming", 90, 5, 6000, 270, 450)),
			observed(t, h, sinking(-70.3, 4500, 700)), observed(t, h, sinking(-70.1, 3000, 700)), observed(t, h, sinking(-70.01, 2100, 700)),
		}
	}
	before := fly(nil)
	high := func(geo.Point) int { return 12000 }
	for name, terrain := range map[string]contract.Terrain{
		"flat":    flat(),
		"unknown": &hills{at: high},
		"failing": &hills{at: high, basis: contract.TerrainMesh, err: errors.New("no mesh")},
	} {
		assert.Equal(t, before, fly(terrain), name)
	}
	assert.NotEqual(t, before, fly(&hills{at: high, basis: contract.TerrainMesh}))
}
