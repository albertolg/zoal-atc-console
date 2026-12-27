package tower_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// miami is KMIA's two runways that cross and the one beside them, from the
// simulator's apt.dat. 12/30 crosses 09/27 3,559 metres from the 09 end and 404
// from the 27 end, which is 2,641 from the 12 end and 212 from the 30 end.
func miami() contract.Surface {
	strip := func(a string, aLat, aLon float64, b string, bLat, bLon float64) contract.Runway {
		return contract.Runway{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: a, LatitudeDeg: aLat, LongitudeDeg: aLon}, {Ident: b, LatitudeDeg: bLat, LongitudeDeg: bLon},
		}}
	}
	return contract.Surface{AirportID: "KMIA", Name: "Miami Intl", Runways: []contract.Runway{
		strip("09", 25.7860992, -80.3148475, "27", 25.7877310, -80.2753500),
		strip("12", 25.7992860, -80.3022920, "30", 25.7866250, -80.2775390),
		strip("08R", 25.8007005, -80.3014304, "26L", 25.8020175, -80.2695354),
	}}
}

// along is a place on a runway of Miami's or its final: meters past the end,
// or short of it where negative, and left of the way the runway is used.
func along(runway string, meters, left float64) (geo.Point, float64) {
	field := miami()
	strip, _ := field.FindRunway(runway)
	from, _ := strip.End(runway)
	to := strip.Ends[0]
	if to.Ident == from.Ident {
		to = strip.Ends[1]
	}
	start := from.Position()
	course := start.BearingTo(to.Position())
	at := start.Destination(course, meters/1852)
	return at.Destination(course-90, left/1852), course
}

// miamiFlight is an aircraft at Miami.
type miamiFlight struct {
	id, runway string
	meters     float64
	left       float64
	kts        float64
	ground     bool
	turned     float64
	fpm        float64
}

func (f *miamiFlight) altitude() float64 {
	if f.ground {
		return 9
	}
	if f.meters >= 0 {
		return 60
	}
	return 60 - f.meters*0.172
}

func (f *miamiFlight) sees(others ...*miamiFlight) contract.WorldView {
	at, course := along(f.runway, f.meters, f.left)
	view := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: f.altitude(),
		GroundTrackDeg: course + f.turned, GroundTrackKnown: true, HeadingDeg: course + f.turned,
		GroundspeedKts: f.kts, OnGround: f.ground,
	}}
	for _, other := range others {
		at, course := along(other.runway, other.meters, other.left)
		view.Tracks = append(view.Tracks, contract.Track{
			ID: "track-" + other.id, FlightID: other.id, Callsign: other.id, Class: contract.TrackParticipant,
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: other.altitude(),
			GroundTrackDeg: course + other.turned, GroundspeedKts: other.kts, OnGround: other.ground,
			VerticalSpeedFpm: other.fpm, Motion: contract.MotionOf(other.kts),
		})
	}
	return view
}

// worksMiami is Tower at Miami working this aircraft, on the runway authority
// every aircraft there shares, whichever console decides.
func worksMiami(t *testing.T, runways *authority, f *miamiFlight) *scenario.Harness {
	t.Helper()
	return worksField(t, miami(), runways, f)
}

func worksField(t *testing.T, field contract.Surface, runways *authority, f *miamiFlight) *scenario.Harness {
	t.Helper()
	intent := map[bool]string{true: "departure_request", false: "inbound_report"}[f.ground]
	h := working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: judging(intent, 0.95, map[string]string{"runway": f.runway}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
		Runways: runways, Weather: reporting(observedAt, contract.Wind{DirectionDeg: 270, SpeedKts: 5}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{
				{ID: "KMIA_TWR", Facility: "KMIA", Role: contract.RoleTower, FrequencyHz: towerChannel},
			}, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KMIA", ElevationFt: 9}, true, nil
		}),
	})
	return h.Flight(contract.FlightView{ID: f.id, Callsign: f.id}).Tune(towerChannel)
}

const milesOut = -1852.0

func crossingHeldBy(runways *authority) string {
	standing, held := runways.held("KMIA crossing 09/27", "12/30")
	if !held {
		return ""
	}
	return standing.FlightID
}

func waiting27() *miamiFlight {
	return &miamiFlight{id: "AAL27", runway: "27", meters: 0, left: 90, ground: true}
}

// A departure on 27 goes through the crossing 404 metres into its roll, and an
// arrival to 30 flies over it just before it lands.
func TestADepartureWaitsForAnArrivalToTheRunwayAcrossIt(t *testing.T) {
	for name, scene := range map[string]struct {
		other miamiFlight
		says  string
	}{
		"short final 30": {miamiFlight{runway: "30", meters: 1.5 * milesOut, kts: 135}, "hold short of runway two seven, landing traffic"},
		// Within 75 metres of the centreline of 27, so on it by the older rule.
		"over the 30 threshold":       {miamiFlight{runway: "30", meters: 100, kts: 130}, "line up and wait"},
		"past the crossing":           {miamiFlight{runway: "30", meters: 400, kts: 125, ground: true}, "cleared for takeoff"},
		"far enough out":              {miamiFlight{runway: "30", meters: 6 * milesOut, kts: 135}, "cleared for takeoff"},
		"short final to the parallel": {miamiFlight{runway: "26L", meters: 1.5 * milesOut, kts: 135}, "cleared for takeoff"},
	} {
		t.Run(name, func(t *testing.T) {
			runways, own := newAuthority(), waiting27()
			scene.other.id = "DAL30"
			assert.Contains(t, says(t, worksMiami(t, runways, own), own.sees(&scene.other), true), scene.says)
			assert.Equal(t, scene.says == "cleared for takeoff", crossingHeldBy(runways) == "AAL27")
		})
	}
}

// Held for the arrival, it goes without calling again once that has passed.
func TestADepartureHeldForTheRunwayAcrossItIsClearedOnceTheArrivalHasPassed(t *testing.T) {
	runways, own := newAuthority(), waiting27()
	h := worksMiami(t, runways, own)
	other := &miamiFlight{id: "DAL30", runway: "30", meters: milesOut, kts: 135}
	require.Contains(t, says(t, h, own.sees(other), true), "hold short")
	assert.Empty(t, says(t, h, own.sees(other), false))
	other.meters, other.ground = 400, true
	assert.Contains(t, says(t, h, own.sees(other), false), "cleared for takeoff")
}

// Cleared and not yet rolling, the departure shows nothing. The arrival, on
// another console, learns of it from the authority.
func TestAnArrivalGoesAroundForADepartureClearedThroughTheCrossing(t *testing.T) {
	runways, departure := newAuthority(), waiting27()
	departing := worksMiami(t, runways, departure)
	require.Contains(t, says(t, departing, departure.sees(), true), "cleared for takeoff")
	require.Equal(t, "AAL27", crossingHeldBy(runways))

	own := &miamiFlight{id: "DAL30", runway: "30", meters: 5 * milesOut, kts: 135}
	h := worksMiami(t, runways, own)
	require.Contains(t, says(t, h, own.sees(departure), true), "cleared to land")
	own.meters = 2 * milesOut
	assert.Empty(t, says(t, h, own.sees(departure), false), "there is still time for it to go")
	own.meters = 0.9 * milesOut
	assert.Equal(t, "DAL30, go around, traffic departing. Go around.", says(t, h, own.sees(departure), false))
	assert.NotNil(t, towerState(t, departing).Clearance, "the departure keeps its clearance")
}

// Through the crossing on its roll, the departure has finished with it.
func TestADepartureGivesTheCrossingBackOnceItIsThrough(t *testing.T) {
	runways, departure := newAuthority(), waiting27()
	departing := worksMiami(t, runways, departure)
	require.Contains(t, says(t, departing, departure.sees(), true), "cleared for takeoff")
	departure.left, departure.kts, departure.meters = 0, 50, 300
	says(t, departing, departure.sees(), false)
	assert.Equal(t, "AAL27", crossingHeldBy(runways))
	departure.kts, departure.meters = 95, 650
	says(t, departing, departure.sees(), false)
	assert.Empty(t, crossingHeldBy(runways))

	own := &miamiFlight{id: "DAL30", runway: "30", meters: 0.9 * milesOut, kts: 135}
	assert.Contains(t, says(t, worksMiami(t, runways, own), own.sees(departure), true), "cleared to land")
}

// However long a cleared departure takes, its crossing stays its own: an
// aircraft standing at the far end of the other runway cannot be seen to be about
// to go.
func TestAClearedDepartureKeepsTheCrossingWhileItStands(t *testing.T) {
	runways, departure := newAuthority(), waiting27()
	h := worksMiami(t, runways, departure)
	require.Contains(t, says(t, h, departure.sees(), true), "cleared for takeoff")
	before, _ := runways.held("KMIA crossing 09/27", "12/30")
	h.Advance(2 * time.Minute)
	says(t, h, departure.sees(), false)
	after, held := runways.held("KMIA crossing 09/27", "12/30")
	require.True(t, held)
	assert.True(t, after.Until.After(before.Until))
}

// Two arrivals to 09 and 12: whoever is at three miles first has the crossing,
// and the other is sent around only if the first is still short of it.
func TestOfTwoArrivalsToRunwaysThatCrossOnlyOneIsSentAround(t *testing.T) {
	for order, firstDecided := range []int{0, 1} {
		runways := newAuthority()
		pair := []*miamiFlight{
			{id: "AAL9", runway: "09", meters: 5 * milesOut, kts: 140},
			{id: "DAL12", runway: "12", meters: 5 * milesOut, kts: 140},
		}
		works := []*scenario.Harness{worksMiami(t, runways, pair[0]), worksMiami(t, runways, pair[1])}
		around := 0
		for i, h := range works {
			require.Contains(t, says(t, h, pair[i].sees(pair[1-i]), true), "cleared to land")
		}
		for pair[0].meters < -200 {
			for _, i := range []int{firstDecided, 1 - firstDecided} {
				if strings.Contains(says(t, works[i], pair[i].sees(pair[1-i]), false), "go around, landing traffic") {
					around++
				}
			}
			for _, f := range pair {
				f.meters += 150
			}
		}
		assert.Equal(t, 1, around, "order %d", order)
	}
}

// 3-10-4 needs the first arrival clear, turning off, or past the crossing, and no
// longer.
func TestALandedArrivalGivesTheCrossingBackAsItTurnsOff(t *testing.T) {
	for name, scene := range map[string]struct {
		change func(*miamiFlight)
		keeps  bool
	}{
		"rolling out":                  {func(f *miamiFlight) { f.meters, f.kts = 1200, 90 }, true},
		"slow, straight on":            {func(f *miamiFlight) { f.meters, f.kts = 1900, 20 }, true},
		"stopped short of it":          {func(f *miamiFlight) { f.meters, f.kts = 1900, 0 }, true},
		"turning off":                  {func(f *miamiFlight) { f.meters, f.kts, f.turned = 1900, 25, 35 }, false},
		"off the edge of the pavement": {func(f *miamiFlight) { f.meters, f.kts, f.left = 2000, 45, 40 }, false},
		"past the crossing":            {func(f *miamiFlight) { f.meters, f.kts = 3600, 30 }, false},
	} {
		t.Run(name, func(t *testing.T) {
			runways, first := newAuthority(), &miamiFlight{id: "AAL9", runway: "09", meters: 2.5 * milesOut, kts: 140}
			h := worksMiami(t, runways, first)
			require.Contains(t, says(t, h, first.sees(), true), "cleared to land")
			require.Equal(t, "AAL9", crossingHeldBy(runways))
			first.ground = true
			scene.change(first)
			says(t, h, first.sees(), false)
			assert.Equal(t, scene.keeps, crossingHeldBy(runways) == "AAL9")
			_, pavement := runways.held("KMIA", "09/27")
			assert.True(t, pavement, "its own runway is another matter")
		})
	}
}

// Inside three miles the landing clearance waits for the crossing too.
func TestAnArrivalCallingCloseInContinuesForTheRunwayAcrossIt(t *testing.T) {
	runways, first := newAuthority(), &miamiFlight{id: "AAL9", runway: "09", meters: 1.2 * milesOut, kts: 140}
	require.Contains(t, says(t, worksMiami(t, runways, first), first.sees(), true), "cleared to land")

	own := &miamiFlight{id: "DAL12", runway: "12", meters: 2.8 * milesOut, kts: 140}
	h := worksMiami(t, runways, own)
	assert.Equal(t, "DAL12, runway one two, continue, landing traffic.", says(t, h, own.sees(first), true))
	require.NoError(t, runways.Release(context.Background(), "KMIA crossing 09/27", "12/30", "AAL9"))
	first.ground, first.meters, first.kts, first.turned = true, 1900, 25, 35
	assert.Contains(t, says(t, h, own.sees(first), false), "cleared to land")
}

// An aircraft this console does not control is seen rolling toward the crossing.
func TestTrafficRollingTowardTheCrossingIsSeen(t *testing.T) {
	for name, scene := range map[string]struct {
		other miamiFlight
		clear bool
	}{
		"rolling on 12 toward it":  {miamiFlight{runway: "12", meters: 1500, kts: 120, ground: true}, false},
		"just off 12, short of it": {miamiFlight{runway: "12", meters: 2300, kts: 150, fpm: 1500}, false},
		"rolling on 30 past it":    {miamiFlight{runway: "30", meters: 600, kts: 90, ground: true}, true},
		"lined up on 12":           {miamiFlight{runway: "12", meters: 40, ground: true}, true},
		"taxiing onto 12":          {miamiFlight{runway: "12", meters: 40, kts: 12, ground: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			runways, own := newAuthority(), waiting27()
			scene.other.id = "N12"
			said := says(t, worksMiami(t, runways, own), own.sees(&scene.other), true)
			assert.Equal(t, scene.clear, strings.Contains(said, "cleared for takeoff"), said)
		})
	}
}

// Behind a departure cleared on the runway across it, this one lines up. It is
// cleared when that one is through.
func TestADepartureLinesUpBehindOneCrossingItsRunway(t *testing.T) {
	runways, first := newAuthority(), &miamiFlight{id: "DAL12", runway: "12", left: 90, ground: true}
	require.Contains(t, says(t, worksMiami(t, runways, first), first.sees(), true), "cleared for takeoff")
	own := waiting27()
	assert.Equal(t, "AAL27, runway two seven, line up and wait.", says(t, worksMiami(t, runways, own), own.sees(first), true))
}

// A departure cleared for takeoff gives the crossing back with the runway.
func TestTheCrossingGoesBackWithTheRunway(t *testing.T) {
	runways, departure := newAuthority(), waiting27()
	h := worksMiami(t, runways, departure)
	require.Contains(t, says(t, h, departure.sees(), true), "cleared for takeoff")
	_, err := h.SessionEnded(context.Background(), "closed")
	require.NoError(t, err)
	assert.Empty(t, crossingHeldBy(runways))
}

// A runway nothing crosses takes no crossing, whoever is on the others.
func TestARunwayThatCrossesNothingIsNotHeldForOneThatDoes(t *testing.T) {
	runways := newAuthority()
	own := &miamiFlight{id: "UPS8", runway: "08R", left: 90, ground: true}
	said := says(t, worksMiami(t, runways, own), own.sees(
		&miamiFlight{id: "AAL9", runway: "09", meters: milesOut, kts: 140},
		&miamiFlight{id: "DAL12", runway: "12", meters: milesOut, kts: 140}), true)
	assert.Contains(t, said, "cleared for takeoff")
}

// One authority answers for every runway, and a mayday on final is what the
// departure in the way is asked to make room for.
func TestADepartureNotYetRollingMakesRoomForAMaydayAcrossItsRunway(t *testing.T) {
	runways, departure := newAuthority(), waiting27()
	require.Contains(t, says(t, worksMiami(t, runways, departure), departure.sees(), true), "cleared for takeoff")

	own := &miamiFlight{id: "DAL30", runway: "30", meters: 2.5 * milesOut, kts: 135}
	h := working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: judging("distress", 0.95, map[string]string{"runway": "30", "problem": "engine failure"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return miami(), true, nil
		}),
		Runways: runways,
	}).Flight(contract.FlightView{ID: own.id, Callsign: own.id}).Tune(towerChannel)
	h.World(own.sees(departure))
	result, err := h.Pilot(context.Background(), "mayday, runway three zero")
	require.NoError(t, err)
	asked := coordinated(t, result.Coordination, "tower.emergency_traffic")
	assert.Equal(t, "AAL27", asked.FlightID)
	assert.Contains(t, string(asked.Payload), "09/27", "by the runway it holds")
}

// Of several runways across its own a departure takes all or none, so that it holds
// nobody up while it waits.
func TestADepartureTakesEveryCrossingOrNone(t *testing.T) {
	field := miami()
	// A third runway laid across 09/27 at its middle, made up for this.
	field.Runways = append(field.Runways, contract.Runway{Ends: []contract.RunwayEnd{
		{Ident: "18", LatitudeDeg: 25.795, LongitudeDeg: -80.295}, {Ident: "36", LatitudeDeg: 25.779, LongitudeDeg: -80.295},
	}})
	runways, own := newAuthority(), waiting27()
	_, taken, err := runways.Hold(context.Background(), contract.RunwayHold{
		Facility: "KMIA crossing 09/27", Runway: "18/36", FlightID: "N18", Purpose: "arrival", Until: observedAt.Add(time.Hour),
	})
	require.NoError(t, err)
	require.True(t, taken)
	h := worksField(t, field, runways, own)
	assert.Contains(t, says(t, h, own.sees(), true), "hold short of runway two seven, landing traffic")
	assert.Empty(t, crossingHeldBy(runways))
	_, pavement := runways.held("KMIA", "09/27")
	assert.False(t, pavement)

	require.NoError(t, runways.Release(context.Background(), "KMIA crossing 09/27", "18/36", "N18"))
	assert.Contains(t, says(t, h, own.sees(), false), "cleared for takeoff")
	assert.Equal(t, "AAL27", crossingHeldBy(runways))
}

// 30 is past the crossing before it touches down, and one that does not stop there
// has finished with it in the air.
func TestAnArrivalPastTheCrossingInTheAirGivesItBack(t *testing.T) {
	runways, own := newAuthority(), &miamiFlight{id: "DAL30", runway: "30", meters: 2 * milesOut, kts: 135}
	h := worksMiami(t, runways, own)
	require.Contains(t, says(t, h, own.sees(), true), "cleared to land")
	require.Equal(t, "DAL30", crossingHeldBy(runways))
	own.meters = 260
	says(t, h, own.sees(), false)
	assert.Empty(t, crossingHeldBy(runways))
}
