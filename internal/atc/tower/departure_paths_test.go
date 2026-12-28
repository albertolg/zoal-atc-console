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

// ohareRunways is the runways at KORD that departures used in the recorded flight, from the
// simulator's apt.dat, and a parallel 240 metres
// beside 27L that is not there.
func ohareRunways() contract.Surface {
	strip := func(a string, aLat, aLon float64, b string, bLat, bLon float64) contract.Runway {
		return contract.Runway{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: a, LatitudeDeg: aLat, LongitudeDeg: aLon}, {Ident: b, LatitudeDeg: bLat, LongitudeDeg: bLon},
		}}
	}
	return contract.Surface{AirportID: "KORD", Name: "Chicago O Hare Intl", Runways: []contract.Runway{
		strip("09R", 41.9839, -87.9316, "27L", 41.9839, -87.8902),
		strip("10L", 41.9689863, -87.9315632, "28R", 41.9690623, -87.8837878),
		strip("04R", 41.9533624, -87.8994235, "22L", 41.9699153, -87.8798039),
		strip("08", 41.98174, -87.9316, "26", 41.98174, -87.8902),
	}}
}

// ohareFixes is the first fixes of the routes flown here, as published.
var ohareFixes = map[string]geo.Point{
	"BOSSY": geo.At(40.646594444, -87.356658333),
	"LOTTE": geo.At(41.935525, -90.556886111),
	"NORTH": geo.At(42.9, -87.9),
	"WEST1": geo.At(41.98, -89.5),
}

// board is every clearance on the field, by flight.
type board map[string]string

func (b board) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b board) Withdraw(context.Context, string, string) error     { return nil }
func (b board) Strip(_ context.Context, id string) (contract.Strip, bool, error) {
	route, found := b[id]
	strip := contract.Strip{FlightID: id, Facility: "KORD", IFR: true, ClearanceID: "cx-" + id}
	if ident, procedure := ohareProcedures[route]; procedure {
		strip.DepartureProcedure = ident.Ident
	} else {
		strip.Route = route + " DCT KANUR"
	}
	return strip, found, nil
}

// ohareProcedures is a procedure off 28R that turns north at once, and one that goes
// straight out.
var ohareProcedures = map[string]contract.Procedure{
	"NORTH1": offRunway28R("NORTH1", 4),
	"WESTT1": offRunway28R("WESTT1", 274),
}

func offRunway28R(ident string, course int) contract.Procedure {
	return contract.Procedure{Ident: ident, Kind: contract.ProcedureSID, Runways: []string{"28R"}, Segments: []contract.ProcedureSegment{{
		Kind: contract.SegmentRunway, Runways: []string{"28R"},
		Legs: []contract.ProcedureLeg{{Path: "VA", CourseDeg: 274, AltitudeFt: 1200}, {Path: "VM", CourseDeg: course}},
	}}}
}

// ohareDeparture is an aircraft at O'Hare with its own controller, as each has.
type ohareDeparture struct {
	h     *scenario.Harness
	track contract.Track
}

type ohareTower struct {
	t       *testing.T
	runways *authority
	flights map[string]*ohareDeparture
	strips  board
	field   contract.Surface
}

func worksOHare(t *testing.T, strips board) *ohareTower {
	t.Helper()
	return &ohareTower{t: t, runways: newAuthority(), flights: map[string]*ohareDeparture{}, strips: strips, field: ohareRunways()}
}

// lined puts an aircraft at the start of a runway.
func (o *ohareTower) lined(id, runway string) *ohareTower {
	field := o.field
	strip, _ := field.FindRunway(runway)
	from, _ := strip.End(runway)
	to := strip.Ends[0]
	if to.Ident == from.Ident {
		to = strip.Ends[1]
	}
	start := from.Position()
	h := working(o.t, field.AirportID, field.AirportID+"_TWR", tower.Dependencies{
		Model: readyThenReadsBack(runway),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
		Runways: o.runways, Weather: reporting(observedAt, contract.Wind{DirectionDeg: 200, SpeedKts: 5}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{{ID: field.AirportID + "_TWR", Facility: field.AirportID, Role: contract.RoleTower, FrequencyHz: towerChannel}}, nil
		}),
		Strips: o.strips,
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			at, found := ohareFixes[ident]
			return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, found, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{
				ICAO: field.AirportID, ElevationFt: 668, MagneticVariationDeg: -4, MagneticVariationKnown: true,
				Procedures: []contract.Procedure{ohareProcedures["NORTH1"], ohareProcedures["WESTT1"]},
			}, true, nil
		}),
	})
	h.Flight(contract.FlightView{ID: id, Callsign: id}).Tune(towerChannel)
	o.flights[id] = &ohareDeparture{h: h, track: contract.Track{
		ID: "track-" + id, FlightID: id, Callsign: id, Class: contract.TrackParticipant, AircraftType: "B738",
		LatitudeDeg: start.LatitudeDeg, LongitudeDeg: start.LongitudeDeg, AltitudeFtMSL: 668, OnGround: true,
		GroundTrackDeg: start.BearingTo(to.Position()),
	}}
	return o
}

// flies puts an aircraft somewhere in the air.
func (o *ohareTower) flies(id string, lat, lon, altitude, track, kts float64) {
	flight, found := o.flights[id]
	if !found {
		flight = &ohareDeparture{track: contract.Track{ID: "track-" + id, FlightID: id, Callsign: id, Class: contract.TrackParticipant, AircraftType: "B738"}}
		o.flights[id] = flight
	}
	flight.track.LatitudeDeg, flight.track.LongitudeDeg, flight.track.AltitudeFtMSL = lat, lon, altitude
	flight.track.GroundTrackDeg, flight.track.GroundspeedKts, flight.track.OnGround = track, kts, false
	flight.track.Motion = contract.MotionMoving
}

// says is what this aircraft hears when it calls, or when it is only looked at again.
func (o *ohareTower) says(id string, calls bool) string {
	o.t.Helper()
	own := o.flights[id]
	view := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: own.track.LatitudeDeg, LongitudeDeg: own.track.LongitudeDeg, AltitudeFtMSL: own.track.AltitudeFtMSL,
		HeadingDeg: own.track.GroundTrackDeg, GroundTrackDeg: own.track.GroundTrackDeg, GroundTrackKnown: true,
		GroundspeedKts: own.track.GroundspeedKts, OnGround: own.track.OnGround, AircraftType: "B738",
	}}
	for other, flight := range o.flights {
		if other != id {
			view.Tracks = append(view.Tracks, flight.track)
		}
	}
	return says(o.t, own.h, view, calls)
}

func (o *ohareTower) advance(by time.Duration) {
	for _, flight := range o.flights {
		if flight.h != nil {
			flight.h.Advance(by)
		}
	}
}

// Simulated O'Hare, minute 103.9: AAL1994 has its takeoff clearance off 22L and is
// still taxiing to it, going west once in the air. AAL1670 is lined up on 27L behind
// AAL562, and goes south. Cleared 40 seconds apart they met at 0.05 miles.
func TestADepartureWaitsForOneClearedAcrossItsCourse(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"})
	o.lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")

	o.flies("AAL562", 41.983902, -87.932728, 1122, 270.7, 186)
	assert.Contains(t, o.says("AAL1670", true), "line up and wait")
}

// Once the first is in the air it will be past the place a minute and more before the
// second gets there, and the second is cleared without calling again.
func TestADepartureGoesOnceTheOtherIsWellAhead(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"})
	o.lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")
	require.Contains(t, o.says("AAL1670", true), "line up and wait")
	readsBackLineUp(t, o.flights["AAL1670"].h)
	assert.Empty(t, o.says("AAL1670", false))

	o.flies("AAL1994", 41.9536, -87.8991, 730, 221, 161)
	o.says("AAL1994", false)
	assert.Contains(t, o.says("AAL1670", false), "cleared for takeoff")
}

// Courses that do not cross never wait: straight out off parallels a mile apart,
// turning away from each other, or a procedure that goes straight.
func TestDeparturesThatDoNotCrossGoTogether(t *testing.T) {
	for name, routes := range map[string]struct{ south, north string }{
		"both straight out":         {"WEST1", "WEST1"},
		"each to its own side":      {"BOSSY", "NORTH"},
		"a procedure straight out":  {"WESTT1", "WEST1"},
		"a procedure, and no strip": {"WESTT1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			strips := board{"SOUTH": routes.south, "NORTH": routes.north}
			if routes.north == "" {
				delete(strips, "NORTH")
			}
			o := worksOHare(t, strips).lined("SOUTH", "28R").lined("NORTH", "27L")
			assert.Contains(t, o.says("SOUTH", true), "cleared for takeoff")
			assert.Contains(t, o.says("NORTH", true), "cleared for takeoff")
		})
	}
}

func TestADepartureWaitsForAProcedureAcrossItsCourse(t *testing.T) {
	o := worksOHare(t, board{"SOUTH": "NORTH1", "NORTH": "WEST1"}).lined("SOUTH", "28R").lined("NORTH", "27L")
	require.Contains(t, o.says("SOUTH", true), "cleared for takeoff")
	assert.Contains(t, o.says("NORTH", true), "line up and wait")
}

// Parallels less than 2,500 feet apart are one runway (5-8-3 a): the second waits until
// the first is in the air, and then for the distance.
func TestACloseParallelIsOneRunway(t *testing.T) {
	o := worksOHare(t, board{"FIRST": "WEST1", "SECOND": "WEST1"}).lined("FIRST", "27L").lined("SECOND", "26")
	require.Contains(t, o.says("FIRST", true), "cleared for takeoff")
	assert.Contains(t, o.says("SECOND", true), "line up and wait")
}

// A stream off another runway does not keep a waiting departure there. The next one in
// it, which nothing else holds, waits for the one that was there first.
func TestAWaitingDepartureHasTheNextTurn(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY", "UAL9": "LOTTE"})
	o.lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")
	require.Contains(t, o.says("AAL1670", true), "line up and wait")
	readsBackLineUp(t, o.flights["AAL1670"].h)

	o.flies("AAL1994", 41.9389, -87.9729, 6200, 271, 250)
	o.says("AAL1994", false)
	o.lined("UAL9", "22L")
	assert.Contains(t, o.says("UAL9", true), "line up and wait")

	o.advance(15 * time.Second)
	assert.Contains(t, o.says("AAL1670", false), "cleared for takeoff")
}

// A departure that ends before it goes is not waited for.
func TestADepartureThatEndsIsNotWaitedFor(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"})
	o.lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")
	_, err := o.flights["AAL1994"].h.SessionEnded(context.Background(), "disconnected")
	require.NoError(t, err)
	delete(o.flights, "AAL1994")
	assert.Contains(t, o.says("AAL1670", true), "cleared for takeoff")
}

// miamiParallels is 08L and 08R at KMIA, 240 metres apart, from the simulator's apt.dat.
func miamiParallels() contract.Surface {
	return contract.Surface{AirportID: "KMIA", Name: "Miami Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "08L", LatitudeDeg: 25.802897, LongitudeDeg: -80.301544}, {Ident: "26R", LatitudeDeg: 25.803981, LongitudeDeg: -80.275431},
		}},
		{WidthFt: 200, Ends: []contract.RunwayEnd{
			{Ident: "08R", LatitudeDeg: 25.8007005, LongitudeDeg: -80.3014304}, {Ident: "26L", LatitudeDeg: 25.8020175, LongitudeDeg: -80.2695354},
		}},
	}}
}

// atTheHoldLine moves an aircraft from the start of its runway to ninety metres beside it.
func (o *ohareTower) atTheHoldLine(id string) {
	track := &o.flights[id].track
	at := track.Position()
	at = at.Destination(track.GroundTrackDeg-90, 90.0/1852)
	track.LatitudeDeg, track.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
}

// clearedAndHeard is an aircraft that has heard its takeoff clearance.
func (o *ohareTower) clearedAndHeard(id string) {
	o.t.Helper()
	require.Contains(o.t, o.says(id, true), "cleared for takeoff")
	delivered(o.t, o.flights[id].h, towerState(o.t, o.flights[id].h).Clearance.ID, true)
}

// losesItsClearance looks at an aircraft that stands, every ten seconds, until it hears
// that its takeoff is cancelled. Every look calls meanwhile first.
func (o *ohareTower) losesItsClearance(id string, meanwhile func()) time.Duration {
	o.t.Helper()
	for waited := time.Duration(0); waited < 10*time.Minute; waited += 10 * time.Second {
		if meanwhile != nil {
			meanwhile()
		}
		o.advance(10 * time.Second)
		text := o.says(id, false)
		if text == "" {
			continue
		}
		o.hearsLast(id)
		if strings.Contains(text, "cancel takeoff clearance") {
			return waited + 10*time.Second
		}
	}
	o.t.Fatal("it never lost its clearance")
	return 0
}

func (o *ohareTower) hearsLast(id string) {
	o.t.Helper()
	require.NoError(o.t, o.flights[id].h.Played(o.t.Context()))
}

// One that has its clearance and does not go, as AAL1445 did on 08R at Miami, is waited
// for until it hears that it has lost it (T93), and no longer. Still on its runway, it
// is in nobody's way but there.
func TestOneThatDoesNotGoIsWaitedForUntilItHasLostItsClearance(t *testing.T) {
	for name, scene := range map[string]struct {
		field         contract.Surface
		first, second string
	}{
		"courses that cross at O'Hare": {ohareRunways(), "22L", "27L"},
		"parallels at Miami":           {miamiParallels(), "08R", "08L"},
	} {
		for where, onRunway := range map[string]bool{"on the runway": true, "at the hold line": false} {
			t.Run(name+", "+where, func(t *testing.T) {
				o := worksOHare(t, board{"FIRST": "LOTTE", "SECOND": "BOSSY"})
				o.field = scene.field
				o.lined("FIRST", scene.first).lined("SECOND", scene.second)
				if !onRunway {
					o.atTheHoldLine("FIRST")
				}
				o.clearedAndHeard("FIRST")
				require.Contains(t, o.says("SECOND", true), "line up and wait")
				readsBackLineUp(t, o.flights["SECOND"].h)

				waited := o.losesItsClearance("FIRST", func() { require.Empty(t, o.says("SECOND", false)) })
				assert.LessOrEqual(t, waited, 200*time.Second)

				o.advance(time.Second)
				require.Empty(t, o.says("FIRST", false))
				var pavement contract.Runway
				for _, runway := range scene.field.Runways {
					if runway.Designates(scene.first) {
						pavement = runway
					}
				}
				hold, held := o.runways.held(scene.field.AirportID, pavement.Name())
				assert.Equal(t, onRunway, held, "given back short of the runway, and kept on it")
				if held {
					assert.Equal(t, "blocked", hold.Purpose)
				}
				assert.Contains(t, o.says("SECOND", false), "cleared for takeoff")
			})
		}
	}
}

// Cleared again when it calls, it is one to wait for again.
func TestOneClearedAgainIsWaitedForAgain(t *testing.T) {
	for where, onRunway := range map[string]bool{"on the runway": true, "at the hold line": false} {
		t.Run(where, func(t *testing.T) {
			o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"}).lined("AAL1994", "22L").lined("AAL1670", "27L")
			if !onRunway {
				o.atTheHoldLine("AAL1994")
			}
			o.clearedAndHeard("AAL1994")
			o.losesItsClearance("AAL1994", nil)
			o.advance(time.Second)
			require.Empty(t, o.says("AAL1994", false))

			again, err := o.flights["AAL1994"].h.Press(t.Context(), "ready_departure")
			require.NoError(t, err)
			require.NotNil(t, again.Transmission)
			require.Contains(t, again.Transmission.Text, "cleared for takeoff")
			assert.Contains(t, o.says("AAL1670", true), "line up and wait")
		})
	}
}

// Nothing ever says whether the first heard its clearance, and it stands there. The one
// waiting has the next turn, so it goes before the first is given its clearance again.
func TestOneNeverKnownToHaveHeardDoesNotKeepTheOthersThere(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"}).lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")
	require.Contains(t, o.says("AAL1670", true), "line up and wait")
	readsBackLineUp(t, o.flights["AAL1670"].h)
	for waited := time.Duration(0); waited < 10*time.Minute; waited += 10 * time.Second {
		o.advance(10 * time.Second)
		require.Empty(t, o.says("AAL1994", false))
		if strings.Contains(o.says("AAL1670", false), "cleared for takeoff") {
			return
		}
	}
	t.Fatal("it was still waiting")
}

// It did hear, though nothing said so, and it is on the move: the others wait for it
// however long that takes.
func TestOneNeverKnownToHaveHeardIsWaitedForWhileItMoves(t *testing.T) {
	o := worksOHare(t, board{"AAL1994": "LOTTE", "AAL1670": "BOSSY"}).lined("AAL1994", "22L").lined("AAL1670", "27L")
	require.Contains(t, o.says("AAL1994", true), "cleared for takeoff")
	o.flights["AAL1994"].track.GroundspeedKts = 5
	for range 60 {
		o.advance(10 * time.Second)
		require.Empty(t, o.says("AAL1994", false))
	}
	assert.Contains(t, o.says("AAL1670", true), "line up and wait")
}
