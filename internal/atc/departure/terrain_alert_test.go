package departure_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// relief is hills with the ground itself under them.
type relief struct {
	hills
	ground  func(geo.Point) float64
	missing bool
}

func (r *relief) Ground(_ context.Context, path []geo.Point) (float64, bool, error) {
	if r.err != nil || r.missing {
		return 0, false, r.err
	}
	highest := r.ground(path[0])
	for _, point := range path {
		highest = max(highest, r.ground(point))
	}
	return highest, true, nil
}

// overland is ground at one height, under one minimum.
func overland(groundFt float64, minimumFt int) *relief {
	return &relief{hills: *level(minimumFt), ground: func(geo.Point) float64 { return groundFt }}
}

const (
	unitedStates  = "USA United States"
	canada        = "CAN Canada"
	newZealand    = "NZL New Zealand"
	unitedKingdom = "GBR United Kingdom"
)

// inCountry is the field in another state, whose transition altitude is low
// enough for this airspace to reach its flight levels where one is given.
func inCountry(country string, transitionFt float64) contract.Airports {
	return contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
		airport, found, err := vectorSID().Airport(ctx, icao)
		airport.Country = country
		if transitionFt > 0 {
			airport.TransitionAltitudeFt, airport.TransitionLevelFt = transitionFt, transitionFt
		}
		return airport, found, err
	})
}

// reporting is a weather source with this field's setting, as old as this.
func reporting(unit contract.PressureUnit, age time.Duration) contract.Weather {
	return contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
		return contract.Observation{Station: station, ObservedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).Add(-age),
			AltimeterHPa: 1006, AltimeterInHg: 30.12, AltimeterUnit: unit}, true, nil
	})
}

func unitIn(country string) contract.PressureUnit {
	if country == unitedStates || country == canada || country == "" {
		return contract.PressureInHg
	}
	return contract.PressureHPa
}

// onItsOwn is a departure on its own navigation that reported going to a level.
func onItsOwn(t *testing.T, deps departure.Dependencies, reportedFt string, next ...judgementStub) *scenario.Harness {
	t.Helper()
	deps.Model = &speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": reportedFt}}}, next...)}
	if deps.Airports == nil {
		deps.Airports = airports()
	}
	deps.Airspace = terminal()
	h := working(t, deps)
	h.World(out(4, 45, 2500))
	says(t, h, "departure, passing two thousand")
	require.True(t, departureState(t, h).Identified)
	return h
}

// onAVector is a departure flying this position's heading toward TUKIR, read
// back, going to five thousand. The ground is not yet what the test makes it.
func onAVector(t *testing.T, deps departure.Dependencies, next ...judgementStub) *scenario.Harness {
	t.Helper()
	deps.Model = &speaking{turns: append([]judgementStub{checkInTurn(), {Intent: "readback", Confidence: 0.95}}, next...)}
	if deps.Airports == nil {
		deps.Airports = vectorSID()
	}
	if deps.Strips == nil {
		deps.Strips = filedOverTheRidge(5000, 0)
	}
	deps.Airspace, deps.Fixes = terminal(), fixes()
	h := working(t, deps)
	h.World(out(2, 45, 1500))
	require.Contains(t, says(t, h, "Ottawa departure, AC21 with you"), "fly heading")
	says(t, h, "climb and maintain five thousand, heading two four zero")
	require.True(t, departureState(t, h).Vector.ReadBack)
	h.Advance(2 * time.Minute)
	return h
}

// sinking is the same aircraft going down at fifteen hundred feet a minute.
func sinking(view contract.WorldView) contract.WorldView {
	view.Ownship.VerticalSpeedFpm = -1500
	return view
}

func transmitted(t *testing.T, h *scenario.Harness, world contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.Advance(2*time.Second).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Transmission
}

// Navigating for itself, an aircraft going down to the ground is told of it and
// to check its altitude, in the words of the field's state. It is told once, and
// again only after it has been clear.
func TestAnAircraftOnItsOwnRouteIsToldToCheckItsAltitude(t *testing.T) {
	for country, words := range map[string]string{
		"":            "TEST123, low altitude alert, check your altitude immediately.",
		unitedStates:  "TEST123, low altitude alert, check your altitude immediately.",
		canada:        "TEST123, low altitude alert, verify your altitude immediately, Ottawa altimeter three zero one two, the minimum IFR altitude is one thousand eight hundred.",
		newZealand:    "TEST123, low altitude warning, check your altitude immediately, QNH is one zero zero six.",
		unitedKingdom: "TEST123, terrain alert, check your altitude, QNH one zero zero six.",
	} {
		t.Run(country, func(t *testing.T) {
			h := onItsOwn(t, departure.Dependencies{Airports: inCountry(country, 0), Terrain: overland(400, 1800),
				Weather: reporting(unitIn(country), time.Minute)}, "5000")
			require.Nil(t, transmitted(t, h, out(8, 45, 2500)))
			alert := transmitted(t, h, sinking(out(8, 45, 1300)))
			require.NotNil(t, alert)
			assert.Equal(t, words, alert.Text)
			assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
			assert.False(t, alert.RequiresReadback, "it asks for no readback")
			assert.Nil(t, departureState(t, h).Climb)

			assert.Nil(t, transmitted(t, h, sinking(out(8, 45, 1250))), "said once")
			assert.Nil(t, transmitted(t, h, out(8, 45, 2500)))
			assert.Nil(t, departureState(t, h).TerrainAlert, "clear of it")
			assert.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))), "another one is another alert")
		})
	}
}

// On this position's heading it is told to climb at once to the level the
// ground ahead needs, which is read back and is its assigned level from then on
// (ICAO Doc 4444 15.7.4.2).
func TestAnAircraftOnAVectorIsToldToClimb(t *testing.T) {
	for country, words := range map[string]string{
		"":            "TEST123, low altitude alert, check your altitude immediately, climb and maintain six thousand, the minimum vectoring altitude in your area is five thousand three hundred.",
		unitedStates:  "TEST123, low altitude alert, check your altitude immediately, climb and maintain six thousand, the minimum vectoring altitude in your area is five thousand three hundred.",
		canada:        "TEST123, terrain warning, immediate safe altitude six thousand.",
		newZealand:    "TEST123, terrain alert, climb to six thousand feet, QNH one zero zero six.",
		unitedKingdom: "TEST123, terrain alert, climb to altitude six thousand feet, QNH one zero zero six.",
	} {
		t.Run(country, func(t *testing.T) {
			ground, book := overland(400, 1500), bookWith("other", 9000)
			h := onAVector(t, departure.Dependencies{Airports: inCountry(country, 0), Terrain: ground, Levels: book,
				Weather: reporting(unitIn(country), time.Minute)}, judgementStub{Intent: "readback", Confidence: 0.95})
			ground.at = func(geo.Point) int { return 5300 }
			ground.ground = func(geo.Point) float64 { return 3000 }
			alert := transmitted(t, h, out(8, 226, 3200))
			require.NotNil(t, alert)
			assert.Equal(t, words, alert.Text)
			assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
			assert.True(t, alert.RequiresReadback)
			assert.Equal(t, []contract.Element{contract.Climb(contract.FeetOf(6000))}, alert.Elements)

			state := departureState(t, h)
			assert.Equal(t, 6000, state.Climb.AltitudeFt)
			assert.Equal(t, 6000, book.levels["flight-1"].AltitudeFt, "the other positions separate from it")
			assert.Contains(t, state.Climb.Text, "six thousand")
			assert.NotContains(t, state.Climb.Text, "alert", "the climb alone is read back")
			assert.Equal(t, "TUKIR", state.Vector.Toward, "it stays on its heading")

			assert.Nil(t, transmitted(t, h, out(8, 226, 3200)))
			assert.Empty(t, says(t, h, "climbing six thousand, test one two three"))
			assert.True(t, departureState(t, h).Climb.ReadBack)
		})
	}
}

// A level above the one the ground needs is not taken away.
func TestAnAlertNeverLowersTheAssignedLevel(t *testing.T) {
	ground := overland(400, 1500)
	h := onAVector(t, departure.Dependencies{Terrain: ground})
	ground.at = func(geo.Point) int { return 3400 }
	ground.ground = func(geo.Point) float64 { return 2500 }
	alert := transmitted(t, h, out(8, 226, 2600))
	require.NotNil(t, alert)
	assert.Contains(t, alert.Text, "climb and maintain five thousand")
}

// A flight level is nearer the ground than it reads on a day of low pressure,
// so the next one up is given, with no altimeter setting: it is not flown on one.
func TestAnAlertsFlightLevelClearsTheGround(t *testing.T) {
	ground := overland(400, 1500)
	h := onAVector(t, departure.Dependencies{Airports: inCountry(newZealand, 10000), Terrain: ground,
		Weather: reporting(contract.PressureHPa, time.Minute)})
	ground.at = func(geo.Point) int { return 10800 }
	ground.ground = func(geo.Point) float64 { return 8000 }
	world := out(8, 226, 8200)
	world.Ownship.PressureAltitudeFt, world.Ownship.PressureAltitudeKnown = 8700, true
	alert := transmitted(t, h, world)
	require.NotNil(t, alert)
	assert.Equal(t, "TEST123, terrain alert, climb to flight level one two zero.", alert.Text)
}

// Where nothing knows the minimum there is no safe level to say.
func TestAnAlertWithNoMinimumIsTheOtherOne(t *testing.T) {
	ground := overland(400, 1500)
	h := onAVector(t, departure.Dependencies{Terrain: ground})
	ground.basis = contract.TerrainUnknown
	ground.ground = func(geo.Point) float64 { return 3000 }
	alert := transmitted(t, h, out(8, 226, 3200))
	require.NotNil(t, alert)
	assert.Equal(t, "TEST123, low altitude alert, check your altitude immediately.", alert.Text)
	assert.Equal(t, 5000, departureState(t, h).Climb.AltitudeFt)
}

// Where the climb does not clear the ground on the heading it is flying, and
// does on the turn toward its route, the turn goes with it.
func TestAnAlertTurnsTheAircraftWhereItsRouteIsClear(t *testing.T) {
	alerted := func(east, south int, traffic bool) (*contract.Transmission, departure.State) {
		ground := overland(400, 1500)
		h := onAVector(t, departure.Dependencies{Terrain: ground, Levels: bookWith("northbound", 6000)})
		// North of TUKIR: on 226 degrees the aircraft flies west over the ridge,
		// and the way to the fix is south of it.
		world := out(12, 226, 3200)
		world.Ownship.LongitudeDeg = -76.31
		west := ridge(-76.36, 5800).at
		ground.at = func(p geo.Point) int {
			if p.LatitudeDeg < 45.1 {
				return max(west(p), east, south)
			}
			return max(west(p), east)
		}
		if traffic {
			world = alongside(world, "northbound", 173, 8, 6000)
			world.Tracks[0].FlightID, world.Tracks[0].GroundspeedKts = "northbound", 210
		}
		ground.ground = func(geo.Point) float64 { return 3000 }
		return transmitted(t, h, world), departureState(t, h)
	}
	alert, state := alerted(1500, 0, false)
	require.NotNil(t, alert)
	assert.Equal(t, "TEST123, low altitude alert, check your altitude immediately, climb and maintain six thousand, "+
		"the minimum vectoring altitude in your area is five thousand eight hundred, "+
		"fly heading one niner five, vectors to TUKIR.", alert.Text)
	assert.Equal(t, state.Climb.ID, state.Vector.ID, "one transmission, one readback")
	assert.Equal(t, 195, state.Vector.HeadingDeg)
	assert.Equal(t, "TEST123, climb and maintain six thousand, fly heading one niner five, vectors to TUKIR.", state.Climb.Text)

	for why, test := range map[string]struct {
		east, south int
		traffic     bool
	}{
		"no higher ahead than where it is": {5800, 0, false},
		"its route is no better":           {1500, 5800, false},
		"traffic is that way":              {1500, 0, true},
	} {
		alert, state = alerted(test.east, test.south, test.traffic)
		require.NotNil(t, alert)
		assert.Contains(t, alert.Text, "climb and maintain six thousand", why)
		assert.NotContains(t, alert.Text, "heading", why)
		assert.Equal(t, 240, state.Vector.HeadingDeg, why)
	}
}

// With no terrain source, no mesh, or a failure to read it, no alert is said.
func TestWithNoGroundToReadNoAlertIsSaid(t *testing.T) {
	missing, failing := overland(400, 1800), overland(400, 1800)
	missing.missing, failing.err = true, errors.New("unreadable")
	for name, ground := range map[string]contract.Terrain{"no port": nil, "no mesh": missing, "an error": failing} {
		t.Run(name, func(t *testing.T) {
			h := onItsOwn(t, departure.Dependencies{Terrain: ground}, "5000")
			assert.Nil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
			assert.Nil(t, departureState(t, h).TerrainAlert)
		})
	}
}

// The runway a departure left is where it is meant to be near the ground, with
// the field's diagram or without it.
func TestADepartureJustOffTheRunwayIsNotAlerted(t *testing.T) {
	ownship := out(0, 0, 0).Ownship
	left := ownship.Position()
	farther := out(6, 45, 0).Ownship
	far := farther.Position()
	end := func(ident string, at geo.Point) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
	}
	surfaces := contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{end("04", left), end("22", left.Ahead(45, 1.5, time.Hour))}},
			{Ends: []contract.RunwayEnd{end("07", far), end("25", far.Ahead(45, 1.5, time.Hour))}},
		}}, true, nil
	})
	low := func(miles float64) contract.WorldView {
		world := out(miles, 45, 480)
		world.Ownship.VerticalSpeedFpm, world.Ownship.GroundspeedKts = 100, 60
		return world
	}
	lifting := func(diagram contract.Surfaces, off string) *scenario.Harness {
		h := onItsOwn(t, departure.Dependencies{Terrain: overland(374, 1800), Surfaces: diagram}, "5000")
		if off != "" {
			_, err := h.Coordination(context.Background(), towerHandoff(off))
			require.NoError(t, err)
		}
		return h
	}
	assert.Nil(t, transmitted(t, lifting(surfaces, "04"), low(1.8)), "off the end of 04")
	assert.Nil(t, transmitted(t, lifting(surfaces, ""), low(1.8)), "the nearest, where Tower named none")
	assert.Nil(t, transmitted(t, lifting(nil, "04"), low(0.2)), "no diagram")
	assert.NotNil(t, transmitted(t, lifting(surfaces, "04"), low(4)))
	assert.Nil(t, transmitted(t, lifting(surfaces, ""), low(6)), "over another runway")
	assert.NotNil(t, transmitted(t, lifting(surfaces, "04"), low(6)), "which is not the one it left")
}

// A descent about to stop at the level the aircraft has is not an alert, and one
// through it is.
func TestADescentToItsLevelIsNotAnAlert(t *testing.T) {
	world := out(8, 45, 1700)
	world.Ownship.VerticalSpeedFpm = -2500
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(374, 1800)}, "1000")
	assert.Nil(t, transmitted(t, h, world))
	world.Ownship.AltitudeFtMSL = 950
	assert.NotNil(t, transmitted(t, h, world))
}

// That level is above the sea: a flight level with low pressure is not.
func TestADescentToAFlightLevelIsMeasuredFromTheSea(t *testing.T) {
	world := out(8, 45, 5200)
	world.Ownship.VerticalSpeedFpm = -2500
	world.Ownship.PressureAltitudeFt, world.Ownship.PressureAltitudeKnown = 5900, true
	flown := func(transitionFt float64) *contract.Transmission {
		return transmitted(t, onItsOwn(t, departure.Dependencies{Airports: inCountry("", transitionFt),
			Terrain: overland(4350, 5000)}, "5000"), world)
	}
	assert.Nil(t, flown(18000))
	assert.NotNil(t, flown(5000))
}

// A turn just read back is taken to be about to be flown, and for a minute.
func TestATurnReadBackIsTakenIntoAccount(t *testing.T) {
	// The aircraft is northeast of the field heading away from it, and the hill
	// is two miles ahead. The turn to TUKIR is right round.
	ownship := out(6, 45, 0).Ownship
	hill := ownship.Position()
	ground := overland(400, 1500)
	fly := func(after time.Duration) *contract.Transmission {
		ground.ground = func(geo.Point) float64 { return 400 }
		h := onAVector(t, departure.Dependencies{Terrain: ground}, judgementStub{Intent: "vector_request", Confidence: 0.95},
			judgementStub{Intent: "readback", Confidence: 0.95})
		h.World(out(4, 45, 2500))
		require.Contains(t, says(t, h, "request vectors"), "fly heading")
		says(t, h, "heading two four zero")
		ground.ground = func(p geo.Point) float64 {
			if p.DistanceNM(hill) < 0.5 {
				return 2500
			}
			return 400
		}
		h.Advance(after)
		return transmitted(t, h, out(4, 45, 2500))
	}
	assert.Nil(t, fly(0))
	assert.NotNil(t, fly(time.Minute))
}

// An aircraft in an emergency is still warned, before it is asked about its
// code, and not on the way down to the field it is landing at.
func TestAnEmergencyIsAlertedToo(t *testing.T) {
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000")
	world := sinking(out(8, 45, 1300))
	world.Ownship.SquawkCode = 7700
	alert := transmitted(t, h, world)
	require.NotNil(t, alert)
	assert.Contains(t, alert.Text, "low altitude alert")
	asked := transmitted(t, h, world)
	require.NotNil(t, asked)
	assert.Contains(t, asked.Text, "squawking emergency")

	t.Run("diverting", func(t *testing.T) {
		// The last hill is a mile and a half out, and a three degree final passes
		// a hundred and fifty feet over it.
		ground := overland(374, 1800)
		ground.ground = func(p geo.Point) float64 {
			if p.DistanceNM(cyow.Position()) > 1.5 {
				return 700
			}
			return 374
		}
		h := onItsOwn(t, departure.Dependencies{Terrain: ground}, "5000",
			judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
			judgementStub{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"runway": "25"}})
		says(t, h, "mayday mayday, engine failure")
		require.Contains(t, says(t, h, "request return to land runway two five"), "cleared direct")
		inbound := func(miles, altitudeFt float64) contract.WorldView {
			world := out(miles, 45, altitudeFt)
			world.Ownship.HeadingDeg, world.Ownship.VerticalSpeedFpm, world.Ownship.GroundspeedKts = 225, -740, 140
			return world
		}
		for miles := 14.0; miles > 1; miles -= 0.5 {
			require.Nil(t, transmitted(t, h, inbound(miles, 374+miles*318)), "a normal final")
		}
		alert := transmitted(t, h, inbound(3, 800))
		require.NotNil(t, alert, "short of the field")
		assert.Contains(t, alert.Text, "check your altitude")
		assert.Nil(t, departureState(t, h).Climb, "nobody tells it to climb")

		require.Nil(t, transmitted(t, h, inbound(18, 5000)))
		assert.NotNil(t, transmitted(t, h, inbound(18, 1100)), "a long way out it is not landing yet")
	})
}

// Terrain and traffic due together: terrain first, alone, and the traffic on
// the next report.
func TestTheTerrainAlertIsSaidBeforeTheTrafficAlert(t *testing.T) {
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000")
	world := ahead(sinking(out(8, 45, 1300)), "oncoming", 4, 1300)
	world.Tracks[0].GroundTrackDeg = 225
	first := transmitted(t, h, world)
	require.NotNil(t, first)
	assert.Contains(t, first.Text, "low altitude alert")
	assert.NotContains(t, first.Text, "traffic")
	second := transmitted(t, h, world)
	require.NotNil(t, second)
	assert.Contains(t, second.Text, "traffic alert")
}

// Only an aircraft on this frequency hears it, and only one this position has
// identified: before that it is another position's, on a channel they share.
func TestAnAlertIsForAnAircraftThisPositionIsWorking(t *testing.T) {
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000")
	h.Tune(towerChannel)
	assert.Nil(t, transmitted(t, h, sinking(out(8, 45, 1300))))

	h = working(t, departure.Dependencies{Airports: airports(), Airspace: terminal(), Terrain: overland(400, 1800)})
	assert.Nil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
}

// Handed on, it is warned until it leaves, and told nothing about its level.
// Back on this channel it is an arrival, and another position's.
func TestAnAircraftHandedOnIsAlertedUntilItLeaves(t *testing.T) {
	handed := func() (*scenario.Harness, *relief) {
		ground := overland(400, 1500)
		h := onAVector(t, departure.Dependencies{Terrain: ground})
		sent := transmitted(t, h, out(30, 226, 5000))
		require.NotNil(t, sent)
		require.Contains(t, sent.Text, "contact Montreal Center")
		ground.at = func(geo.Point) int { return 5300 }
		ground.ground = func(geo.Point) float64 { return 3000 }
		return h, ground
	}
	h, _ := handed()
	alert := transmitted(t, h, out(30, 226, 3200))
	require.NotNil(t, alert)
	assert.Equal(t, "TEST123, low altitude alert, check your altitude immediately.", alert.Text)

	h, _ = handed()
	h.Tune(centreChannel)
	assert.Nil(t, transmitted(t, h, out(30, 226, 4000)))
	h.Tune(departureChannel)
	assert.Nil(t, transmitted(t, h, out(10, 226, 3200)))
}

// Sent on again from here, it is this position's to warn until it leaves again.
func TestAnAircraftHandedOnAgainIsAlerted(t *testing.T) {
	ground := overland(400, 1500)
	h := onAVector(t, departure.Dependencies{Terrain: ground, Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 135150000}}, nil
	})}, judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure", "runway": "25"}})
	require.Contains(t, transmitted(t, h, out(30, 226, 5000)).Text, "contact Montreal Center")
	h.Tune(centreChannel)
	require.Nil(t, transmitted(t, h, out(31, 226, 5000)))
	h.Tune(departureChannel)
	require.Contains(t, says(t, h, "mayday mayday, engine failure, returning to runway two five"), "contact Approach")
	assert.NotNil(t, transmitted(t, h, sinking(out(20, 226, 1300))))
}

// Handed to the centre on the same channel, the centre is the one to warn it.
func TestAnAircraftHandedOnOnThisChannelIsNotAlertedTwice(t *testing.T) {
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000")
	h.Station(contract.StationView{ID: "CYOW_CZUL_CTR_DEP", Facility: "CYOW", Name: "MONTREAL",
		FrequencyHz: centreChannel, CombinedWith: contract.RoleCenter}).Tune(centreChannel)
	require.Nil(t, transmitted(t, h, out(30, 45, 5000)))
	require.Equal(t, "center", departureState(t, h).HandedTo)
	assert.Nil(t, transmitted(t, h, sinking(out(30, 45, 1300))))
}

// A pilot who has just been warned is not sent to another frequency until they
// answer, or a minute has passed.
func TestAHandoffWaitsForTheAnswerToTheAlert(t *testing.T) {
	warned := func(next ...judgementStub) *scenario.Harness {
		h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000", next...)
		require.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
		return h
	}
	leaving := sinking(out(30, 45, 1300))
	h := warned(judgementStub{Intent: "off_procedure", Confidence: 0.95})
	assert.Nil(t, transmitted(t, h, leaving))
	assert.Empty(t, says(t, h, "checking altitude"))
	assert.Contains(t, transmitted(t, h, leaving).Text, "contact Montreal Center")

	assert.Contains(t, transmitted(t, warned(), out(30, 45, 5000)).Text, "contact Montreal Center", "clear of the ground")

	h = warned()
	assert.Nil(t, transmitted(t, h, leaving))
	assert.Contains(t, transmitted(t, h.Advance(time.Minute), leaving).Text, "contact Montreal Center")
}

// Two that did not play are followed by one every 30 seconds, in turn. One that plays ends it.
func TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead(t *testing.T) {
	for name, climbs := range map[string]bool{"told to climb": true, "told to check it": false} {
		t.Run(name, func(t *testing.T) {
			ground := overland(400, 1500)
			h, from := onItsOwn(t, departure.Dependencies{Terrain: ground}, "5000"), sinking(out(8, 45, 1300))
			if climbs {
				h, from = onAVector(t, departure.Dependencies{Terrain: ground}), out(8, 226, 3200)
				ground.at = func(geo.Point) int { return 5300 }
				ground.ground = func(geo.Point) float64 { return 3000 }
			}
			var at []int
			for second := 0; second <= 90; second += 5 { // a report moves the clock two seconds
				alert := transmitted(t, h.Advance(3*time.Second), from)
				if alert == nil || !strings.Contains(alert.Text, "altitude alert") {
					continue
				}
				at = append(at, second)
				assert.Equal(t, climbs, strings.Contains(alert.Text, "climb and maintain"))
				assert.Equal(t, len(at) <= 2, alert.Category == contract.CategorySafetyAlert, "at %d s", second)
				assert.Equal(t, len(at) <= 2, alert.StaleAt.IsZero(), "at %d s", second)
				if len(at) < 4 {
					_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: alert.ID, Reason: "voice_failed"})
					require.NoError(t, err)
				}
			}
			assert.Equal(t, []int{0, 5, 35, 65}, at)
		})
	}
}

// One that never played is said once more on the next report, and not on every report. The
// climb nobody heard was never assigned.
func TestAnAlertThatNeverPlayedIsSaidAgainOnce(t *testing.T) {
	ground := overland(400, 1500)
	h := onAVector(t, departure.Dependencies{Terrain: ground})
	ground.at = func(geo.Point) int { return 5300 }
	ground.ground = func(geo.Point) float64 { return 3000 }
	for range 2 {
		alert := transmitted(t, h, out(8, 226, 3200))
		require.NotNil(t, alert)
		assert.Contains(t, alert.Text, "climb and maintain six thousand")
		_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: alert.ID, Reason: "voice_failed"})
		require.NoError(t, err)
		assert.Nil(t, departureState(t, h).Climb)
	}
	assert.Nil(t, transmitted(t, h, out(8, 226, 3200)))
}

// What the pilot says to the alert is accepted in silence, whatever the model
// makes of it, and the next thing they say is heard as usual.
func TestTheAnswerToTheAlertIsAcceptedInSilence(t *testing.T) {
	for _, intent := range []string{"readback", "off_procedure", "unknown", "check_in"} {
		t.Run(intent, func(t *testing.T) {
			said := judgementStub{Intent: intent, Confidence: 0.95}
			h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000", said, said,
				judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "6000"}})
			require.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
			assert.Empty(t, says(t, h, "checking altitude, test one two three"))
			assert.True(t, departureState(t, h).TerrainAlert.Answered)
			assert.NotEmpty(t, says(t, h, "checking altitude, test one two three"), "once")
		})
	}
	t.Run("a request", func(t *testing.T) {
		h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000",
			judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "6000"}})
		require.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
		assert.Contains(t, says(t, h, "request six thousand"), "climb and maintain six thousand")
	})
	t.Run("long after", func(t *testing.T) {
		h := onItsOwn(t, departure.Dependencies{Terrain: overland(400, 1800)}, "5000", judgementStub{Intent: "off_procedure", Confidence: 0.95})
		require.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
		assert.NotEmpty(t, says(t, h.Advance(2*time.Minute), "what is that on the left"))
	})
}

// A readback of an instruction still owed is taken as that, and a wrong one is
// the answer to the alert rather than a correction.
func TestAnInstructionStillOwedCanBeReadBackAfterTheAlert(t *testing.T) {
	for name, verdict := range map[string]readbackVerdict{"right": readBackCorrectly(), "wrong": readBackWrongly("altitude", "6000", "altitude")} {
		t.Run(name, func(t *testing.T) {
			deps := departure.Dependencies{Airports: airports(), Airspace: terminal(), Terrain: overland(400, 1800),
				Model: &speaking{readback: verdict, turns: []judgementStub{checkInTurn(),
					{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "6000"}},
					{Intent: "readback", Confidence: 0.95}}}}
			h := working(t, deps)
			h.World(out(4, 45, 2500))
			says(t, h, "departure, passing two thousand")
			require.Contains(t, says(t, h, "request six thousand"), "climb and maintain six thousand")
			require.NotNil(t, transmitted(t, h, sinking(out(8, 45, 1300))))
			assert.Empty(t, says(t, h, "checking altitude, climbing six thousand"))
			assert.Equal(t, name == "right", departureState(t, h).Climb.ReadBack)
		})
	}
}

// The climb an alert gave is owed its readback like any other: one called a
// check-in is checked, "climbing" alone leaves it waiting, and a wrong one is
// corrected.
func TestTheClimbOfAnAlertIsReadBack(t *testing.T) {
	answer := func(intent, words string, verdict readbackVerdict) (string, departure.State) {
		ground := overland(400, 1500)
		model := &speaking{turns: []judgementStub{checkInTurn(), {Intent: "readback", Confidence: 0.95}, {Intent: intent, Confidence: 0.95}}}
		h := working(t, departure.Dependencies{Model: model, Airports: vectorSID(), Airspace: terminal(), Fixes: fixes(),
			Strips: filedOverTheRidge(5000, 0), Terrain: ground})
		h.World(out(2, 45, 1500))
		says(t, h, "Ottawa departure, AC21 with you")
		says(t, h, "five thousand, heading two four zero")
		model.readback = verdict
		ground.at = func(geo.Point) int { return 5300 }
		ground.ground = func(geo.Point) float64 { return 3000 }
		require.NotNil(t, transmitted(t, h, out(8, 226, 3200)))
		return says(t, h, words), departureState(t, h)
	}
	said, state := answer("check_in", "passing four thousand for six thousand", readBackCorrectly())
	assert.Empty(t, said)
	assert.True(t, state.Climb.ReadBack)

	said, state = answer("off_procedure", "climbing", readBackCorrectly())
	assert.Empty(t, said)
	assert.False(t, state.Climb.ReadBack)

	said, state = answer("readback", "climbing seven thousand", readBackWrongly("altitude", "6000", "7000"))
	assert.Equal(t, "TEST123, negative. climb and maintain six thousand.", said)
	assert.True(t, state.TerrainAlert.Answered)
}

// The heading given with a level the alert has replaced is reminded about
// without that level.
func TestAHeadingStillOwedIsNotRemindedWithTheOldLevel(t *testing.T) {
	ground := overland(400, 1500)
	h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn(), {Intent: "readback", Confidence: 0.95}}},
		Airports: vectorSID(), Airspace: terminal(), Fixes: fixes(), Strips: filedOverTheRidge(5000, 0), Terrain: ground})
	h.World(out(8, 226, 3200))
	require.Contains(t, says(t, h, "Ottawa departure, AC21 with you"), "climb and maintain five thousand, fly heading")
	first := departureState(t, h).Vector.ID
	ground.at = func(geo.Point) int { return 5300 }
	ground.ground = func(geo.Point) float64 { return 3000 }
	require.Contains(t, transmitted(t, h, out(8, 226, 3200)).Text, "climb and maintain six thousand")

	state := departureState(t, h)
	assert.Equal(t, first, state.Vector.ID)
	assert.Regexp(t, `^TEST123, fly heading \S+ \S+ \S+, vectors to TUKIR\.$`, state.Vector.Text)
	assert.Equal(t, 6000, state.Climb.AltitudeFt)
}

// A level owed for traffic that is under the one the ground needs is not given
// back.
func TestALevelOwedUnderTheAlertsIsForgotten(t *testing.T) {
	owedAfter := func(minimumFt int) int {
		ground := overland(400, 1500)
		h := onAVector(t, departure.Dependencies{Terrain: ground, Levels: bookWith("above", 7000)},
			judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "7000"}})
		h.World(ahead(out(6, 226, 3200), "above", 1, 7000))
		require.Contains(t, says(t, h, "request seven thousand"), "unable seven thousand due traffic")
		require.Equal(t, 7000, departureState(t, h).WantedFt)
		ground.at = func(geo.Point) int { return minimumFt }
		ground.ground = func(geo.Point) float64 { return 3000 }
		require.Contains(t, transmitted(t, h, out(8, 226, 3200)).Text, "climb and maintain")
		return departureState(t, h).WantedFt
	}
	assert.Equal(t, 7000, owedAfter(5300))
	assert.Zero(t, owedAfter(7800))
}

// An altimeter setting nobody is flying on is not said.
func TestAnOldAltimeterSettingIsNotSaid(t *testing.T) {
	alert := func(weather contract.Weather, transitionFt float64) string {
		h := onItsOwn(t, departure.Dependencies{Airports: inCountry(newZealand, transitionFt), Terrain: overland(400, 1800), Weather: weather}, "5000")
		return transmitted(t, h, sinking(out(8, 45, 1300))).Text
	}
	const bare = "TEST123, low altitude warning, check your altitude immediately."
	assert.Equal(t, bare, alert(nil, 0))
	assert.Equal(t, bare, alert(reporting(contract.PressureHPa, 2*time.Hour), 0))
	assert.Equal(t, bare, alert(reporting(contract.PressureHPa, time.Minute), 1000), "at the flight levels")
	assert.Contains(t, alert(reporting(contract.PressureInHg, time.Minute), 0), "immediately, altimeter three zero one two.")
}

// A pilot who chose another language hears both alerts in it, and the
// transmission still carries the English every check reads.
func TestTheTerrainAlertsAreSaidInThePilotsLanguage(t *testing.T) {
	for language, words := range map[contract.Language][2]string{
		"es": {"aviso de baja altitud, compruebe su altitud inmediatamente, el QNH es", "alerta de terreno, "},
		"fr": {"avertissement de basse altitude, vérifiez votre altitude immédiatement, le QNH est", "alerte relief, "},
		"it": {"avviso di bassa quota, controllate immediatamente la vostra altitudine, il QNH è", "allarme terreno, "},
	} {
		t.Run(string(language), func(t *testing.T) {
			deps := departure.Dependencies{Airports: inCountry("ITA Italy", 0), Weather: reporting(contract.PressureHPa, time.Minute),
				Terrain: overland(400, 1800)}
			h := onItsOwn(t, deps, "5000")
			h.Speaking(language)
			alert := transmitted(t, h, sinking(out(8, 45, 1300)))
			require.NotNil(t, alert)
			assert.Contains(t, alert.Spoken, words[0])
			assert.Contains(t, alert.Text, "QNH is one zero zero six")

			ground := overland(400, 1500)
			deps.Terrain = ground
			h = onAVector(t, deps)
			h.Speaking(language)
			ground.at = func(geo.Point) int { return 5300 }
			ground.ground = func(geo.Point) float64 { return 3000 }
			alert = transmitted(t, h, out(8, 226, 3200))
			require.NotNil(t, alert)
			assert.Contains(t, alert.Spoken, words[1])
			assert.NotContains(t, strings.ToLower(alert.Spoken), "climb")
			assert.Contains(t, alert.Text, "terrain alert, climb to six thousand feet")
		})
	}
}

// Traffic nearby that is not an alert is not called on top of one for the
// ground.
func TestATrafficAdvisoryWaitsAfterATerrainAlert(t *testing.T) {
	// Level with the ground under it, and traffic coming inside the minima in
	// three minutes.
	h := onItsOwn(t, departure.Dependencies{Terrain: overland(1100, 1800)}, "5000")
	world := ahead(out(8, 45, 1300), "ahead", 15, 1300)
	world.Tracks[0].GroundspeedKts = 100
	world.Tracks[0].GroundTrackDeg = 225
	require.Contains(t, transmitted(t, h, world).Text, "low altitude alert")
	assert.Nil(t, transmitted(t, h, world))
	assert.Contains(t, transmitted(t, h.Advance(20*time.Second), world).Text, "traffic, twelve o'clock")
}

// The levels this position gives are compared with the ground where they will
// be flown. With the altimeter six hundred feet under standard, flight level one
// one zero is at 10,400 feet, and where the flight levels start above it eleven
// thousand is at eleven thousand.
func TestAFlightLevelIsComparedWithTheGroundFromTheSea(t *testing.T) {
	low := func(view contract.WorldView) contract.WorldView {
		view.Ownship.PressureAltitudeFt, view.Ownship.PressureAltitudeKnown = view.Ownship.AltitudeFtMSL+600, true
		return view
	}
	type flown func(transitionFt float64) string
	ask := func(feet string) judgementStub {
		return judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": feet}}
	}
	for name, test := range map[string]struct {
		fly              flown
		altitude, levels string
	}{
		"the level given with a turn": {func(transitionFt float64) string {
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn()}},
				Airports: inCountry("", transitionFt), Airspace: terminal(), Fixes: fixes(),
				Strips: filedOverTheRidge(10000, 33000), Terrain: ridge(westOfField, 10800)})
			h.World(low(out(6, 45, 9500)))
			return says(t, h, "Ottawa departure, AC21 with you")
		}, "climb and maintain one one thousand, fly heading", "climb and maintain flight level one two zero, fly heading"},
		"the turn that needs no other level": {func(transitionFt float64) string {
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn()}},
				Airports: inCountry("", transitionFt), Airspace: terminal(), Fixes: fixes(),
				Strips: filedOverTheRidge(11000, 0), Terrain: ridge(westOfField, 10800)})
			h.World(low(out(6, 45, 9500)))
			return says(t, h, "Ottawa departure, AC21 with you")
		}, "climb and maintain one one thousand, fly heading", "climb and maintain flight level one one zero."},
		"a higher one where that is short": {func(transitionFt float64) string {
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn()}},
				Airports: inCountry("", transitionFt), Airspace: terminal(), Fixes: fixes(),
				Strips: filedOverTheRidge(11000, 33000), Terrain: ridge(westOfField, 10800)})
			h.World(low(out(6, 45, 9500)))
			return says(t, h, "Ottawa departure, AC21 with you")
		}, "climb and maintain one one thousand, fly heading", "climb and maintain flight level one two zero, fly heading"},
		"part of a level traffic holds": {func(transitionFt float64) string {
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn()}},
				Airports: inCountry("", transitionFt), Airspace: terminal(), Fixes: fixes(), Levels: bookWith("leader", 12000),
				Strips: filedOverTheRidge(12000, 0), Terrain: ridge(westOfField, 10800)})
			world := low(ahead(out(6, 45, 9900), "leader", 2, 12000))
			world.Tracks[0].GroundTrackDeg = 226
			h.World(world)
			return says(t, h, "Ottawa departure, AC21 with you")
		}, "climb and maintain one one thousand, expect higher, fly heading", "six miles northeast of Ottawa, fly heading"},
		"a climb above the level it has": {func(transitionFt float64) string {
			ground := level(1500)
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "readback", Confidence: 0.95}, ask("11500")}}, Airports: inCountry("", transitionFt), Airspace: terminal(),
				Fixes: fixes(), Strips: filedOverTheRidge(11000, 0), Terrain: ground})
			h.World(low(out(2, 45, 1500)))
			says(t, h, "Ottawa departure, AC21 with you")
			says(t, h, "one one thousand, heading two four zero")
			ground.at = func(geo.Point) int { return 13000 }
			h.World(low(out(4, 230, 9000)))
			return says(t, h, "request one one thousand five hundred")
		}, "climb and maintain one one thousand five hundred", "climb and maintain flight level one one five"},
		"a level owed below": {func(transitionFt float64) string {
			h := onItsOwn(t, departure.Dependencies{Airports: inCountry("", transitionFt), Strips: cleared("4776", 11000),
				Levels: bookWith("behind", 11000), Terrain: level(10800)}, "11000", judgementStub{Intent: "readback", Confidence: 0.95})
			says(t, h, "one one thousand")
			world := low(ahead(out(8, 45, 11000), "behind", -7, 11000))
			world.Tracks[0].GroundspeedKts = 400
			require.Contains(t, report(t, h, world), "climb and maintain")
			report(t, h, low(out(10, 45, 12000)))
			return "heard [" + report(t, h, low(out(10, 45, 12000))) + "]"
		}, "descend and maintain one one thousand", "heard []"},
		"a direct in an emergency": {func(transitionFt float64) string {
			h := onItsOwn(t, departure.Dependencies{Airports: inCountry("", transitionFt), Terrain: ridge(westOfField, 10800)}, "11000",
				judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure", "runway": "25"}})
			h.World(low(out(6, 45, 10500)))
			return says(t, h, "mayday mayday, engine failure, returning to runway two five")
		}, "cleared direct Ottawa", "roger mayday, Ottawa"},
		"a descent asked for": {func(transitionFt float64) string {
			h := onItsOwn(t, departure.Dependencies{Airports: inCountry("", transitionFt), Terrain: level(10800)}, "13000", ask("11000"))
			h.World(low(out(8, 45, 12400)))
			return says(t, h, "request one one thousand")
		}, "and maintain one one thousand", "unable flight level one one zero due terrain"},
		"a strip's level below it at the check-in": {func(transitionFt float64) string {
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn()}},
				Airports: inCountry("", transitionFt), Airspace: terminal(), Strips: cleared("4776", 11000), Terrain: level(10800)})
			h.World(low(out(8, 45, 12400)))
			return says(t, h, "Ottawa departure, AC21 with you")
		}, "and maintain one one thousand", "TEST123, radar contact, eight miles northeast of Ottawa."},
		"a level under the assigned one": {func(transitionFt float64) string {
			ground := level(1500)
			h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn(),
				{Intent: "readback", Confidence: 0.95}, ask("11000")}}, Airports: inCountry("", transitionFt), Airspace: terminal(),
				Fixes: fixes(), Strips: filedOverTheRidge(12000, 0), Terrain: ground})
			h.World(low(out(2, 45, 1500)))
			says(t, h, "Ottawa departure, AC21 with you")
			says(t, h, "one two thousand, heading two four zero")
			ground.at = func(geo.Point) int { return 10800 }
			h.World(low(out(4, 230, 9000)))
			return says(t, h, "request one one thousand")
		}, "and maintain one one thousand", "unable flight level one one zero due terrain"},
		"traffic above, resolved below": {func(transitionFt float64) string {
			h := onItsOwn(t, departure.Dependencies{Airports: inCountry("", transitionFt), Levels: bookWith("behind", 11000), Terrain: level(9800)}, "11000")
			world := low(ahead(out(8, 45, 11000), "behind", -7, 11000))
			world.Tracks[0].GroundspeedKts = 400
			return report(t, h, world)
		}, "descend and maintain one zero thousand", "climb and maintain flight level one two zero"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Contains(t, test.fly(18000), test.altitude)
			assert.Contains(t, test.fly(10000), test.levels)
		})
	}
}

// A whole departure over flat ground, from just off the runway to the handoff
// and past it, hears the same words with and without a terrain source.
func TestADepartureOverFlatGroundHearsNothingNew(t *testing.T) {
	fly := func(ground contract.Terrain) []string {
		h := working(t, departure.Dependencies{Model: &speaking{turns: []judgementStub{checkInTurn(),
			{Intent: "readback", Confidence: 0.95}, {Intent: "readback", Confidence: 0.95}, {Intent: "readback", Confidence: 0.95}}},
			Airports: inCountry(canada, 0), Airspace: terminal(), Fixes: fixes(), Strips: filedOverTheRidge(5000, 33000),
			Weather: reporting(contract.PressureInHg, time.Minute), Terrain: ground})
		climbing := func(miles, bearing, feet float64) string {
			world := out(miles, bearing, feet)
			world.Ownship.VerticalSpeedFpm = 1800
			said := transmitted(t, h.Advance(20*time.Second), world)
			if said == nil {
				return ""
			}
			return said.Text
		}
		h.World(out(1, 45, 900))
		heard := []string{says(t, h, "Ottawa departure, AC21 with you"), says(t, h, "five thousand, heading two four zero"),
			climbing(2, 45, 1500), climbing(6, 230, 4100), says(t, h, "direct TUKIR"), climbing(7, 230, 4500),
			says(t, h, "one two thousand"), climbing(20, 230, 11500), climbing(21, 230, 11900)}
		h.Tune(centreChannel)
		return append(heard, climbing(22, 230, 12500))
	}
	without := fly(nil)
	all := strings.Join(without, "\n")
	for _, heard := range []string{"vectors to TUKIR", "proceed direct TUKIR", "one two thousand", "contact Montreal Center"} {
		require.Contains(t, all, heard)
	}
	assert.Equal(t, without, fly(overland(374, 2900)))
}
