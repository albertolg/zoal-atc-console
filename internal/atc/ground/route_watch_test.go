package ground_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// spot is a place on the wrong-turn field, in metres east and north of the
// start of Alpha.
type spot struct{ east, north float64 }

func (s *spot) point() geo.Point {
	const latitude, longitude, perDegree = 40.0, -100.0, 111120.0
	return geo.At(latitude+s.north/perDegree,
		longitude+s.east/(perDegree*math.Cos(latitude*math.Pi/180)))
}

// wrongTurns are places on the field the wrong turns are taken on. The way to
// runway 18 is Alpha, Delta, Echo. Charlie is a turn too early and twenty
// metres longer. Alpha continues past Delta to the runway.
//
//	        c2 ---E--- d2 ---E--- h18 |
//	        |          |              |
//	        C          D              | 18/36
//	        |          |              |
//	a0 --A- a1 ---A--- a2 ---A--- a3 -|
//	|       |
//	gate    ramp (no name)
var wrongTurns = map[string]spot{
	"gate": {0, -60}, "a0": {0, 0}, "a1": {300, 0}, "a2": {600, 0}, "a3": {900, 0},
	"ramp": {300, -300}, "c1": {300, 200}, "c2": {300, 420},
	"d1": {600, 200}, "d2": {600, 400}, "h18": {900, 400},
}

func wrongTurnField(change ...func(*contract.Surface)) contract.Surface {
	place := func(id string, kind contract.SurfaceNodeKind, name, runway string) contract.SurfaceNode {
		wrongTurn := wrongTurns[id]
		at := wrongTurn.point()
		return contract.SurfaceNode{ID: id, Kind: kind, Name: name, Runway: runway,
			LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}
	}
	end := func(ident string, at spot) contract.RunwayEnd {
		p := at.point()
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg}
	}
	surface := contract.Surface{
		AirportID: "WRONG", Name: "Wrong Turn Test Field",
		Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
			end("18", spot{1000, 500}), end("36", spot{1000, -1500}),
		}, WidthFt: 150}},
		Nodes: []contract.SurfaceNode{
			place("gate", contract.SurfaceParking, "Gate 1", ""),
			place("ramp", contract.SurfaceTaxiway, "", ""),
			place("a0", contract.SurfaceTaxiway, "", ""), place("a1", contract.SurfaceTaxiway, "", ""),
			place("a2", contract.SurfaceTaxiway, "", ""), place("a3", contract.SurfaceRunwayHold, "", "18"),
			place("c1", contract.SurfaceTaxiway, "", ""), place("c2", contract.SurfaceTaxiway, "", ""),
			place("d1", contract.SurfaceTaxiway, "", ""), place("d2", contract.SurfaceTaxiway, "", ""),
			place("h18", contract.SurfaceRunwayHold, "", "18"),
		},
		Edges: []contract.SurfaceEdge{
			{From: "gate", To: "a0"}, {From: "a0", To: "a1", Taxiway: "A"}, {From: "a1", To: "a2", Taxiway: "A"},
			{From: "a2", To: "a3", Taxiway: "A"}, {From: "a1", To: "ramp"},
			{From: "a1", To: "c1", Taxiway: "C"}, {From: "c1", To: "c2", Taxiway: "C"},
			{From: "a2", To: "d1", Taxiway: "D"}, {From: "d1", To: "d2", Taxiway: "D"},
			{From: "c2", To: "d2", Taxiway: "E"}, {From: "d2", To: "h18", Taxiway: "E"},
		},
	}
	for _, apply := range change {
		apply(&surface)
	}
	return surface
}

// driven is an aircraft taxied about the wrong-turn field, a report every two
// seconds as activation delivers them.
type driven struct {
	*scenario.Harness
	t *testing.T
}

// driving is an aircraft at the gate that has been cleared to runway 18 and has
// heard the instruction.
func driving(t *testing.T, surface contract.Surface, zones contract.SurfaceZones) driven {
	t.Helper()
	return drivingSaying(t, surface, zones)
}

// drivingSaying is driving with the judgements the pilot's later transmissions
// get, in order.
func drivingSaying(t *testing.T, surface contract.Surface, zones contract.SurfaceZones, later ...judgementStub) driven {
	t.Helper()
	heard := judging("taxi_request", 0.95, map[string]string{"destination": "runway 18"})
	if len(later) > 0 {
		heard = &speaking{turns: append([]judgementStub{
			heardAs("taxi_request", map[string]string{"destination": "runway 18"}),
		}, later...)}
	}
	require.NoError(t, surface.Validate())
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: heard, Zones: zones,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return surface, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "WRONG_GND", Facility: "WRONG", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	d := driven{h, t}
	d.at(wrongTurns["gate"], 0, 0)
	result, err := h.Pilot(t.Context(), "taxi to runway one eight")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Equal(t, "TEST123, taxi to runway one eight via Alpha, Delta, Echo, hold short of runway one eight.",
		result.Transmission.Text)
	require.NoError(t, h.Played(t.Context()))
	return d
}

func (d *driven) at(where spot, heading, knots float64) {
	p := where.point()
	d.World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg,
		HeadingDeg: heading, GroundspeedKts: knots, OnGround: true,
	}})
}

func (d *driven) report() atcruntime.Result {
	d.t.Helper()
	d.Advance(2 * time.Second)
	result, err := d.WorldChanged(d.t.Context(), contract.WorldPositionReport, "")
	require.NoError(d.t, err)
	return result
}

// along taxis from one place to another at fifteen knots and stops at the first
// thing said, which it returns with the distance taxied by then. An empty
// result means nothing was said.
func (d *driven) along(from, to spot) (atcruntime.Result, float64) {
	d.t.Helper()
	east, north := to.east-from.east, to.north-from.north
	length := math.Hypot(east, north)
	heading := math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
	for gone := 0.0; gone < length; gone += 15.4 {
		d.at(spot{from.east + east*gone/length, from.north + north*gone/length}, heading, 15)
		if result := d.report(); result.Transmission != nil {
			return result, gone
		}
	}
	return atcruntime.Result{}, length
}

// taxied is along for a stretch on which nothing should be said.
func (d *driven) taxied(through ...string) {
	d.t.Helper()
	for i := 0; i+1 < len(through); i++ {
		result, _ := d.along(wrongTurns[through[i]], wrongTurns[through[i+1]])
		if result.Transmission != nil {
			require.Fail(d.t, "said something", "%s to %s: %s", through[i], through[i+1], result.Transmission.Text)
		}
	}
}

// stopped keeps the aircraft still for this many reports and returns the first
// thing said.
func (d *driven) stopped(where spot, heading float64, reports int) atcruntime.Result {
	d.t.Helper()
	d.at(where, heading, 0)
	for range reports {
		if result := d.report(); result.Transmission != nil {
			return result
		}
	}
	return atcruntime.Result{}
}

func (d *driven) state() ground.State { d.t.Helper(); return groundState(d.t, d.Harness) }

const correctedOnCharlie = "TEST123, you are off your route on Charlie, taxi to runway one eight via Charlie, Echo, hold short of runway one eight."

// An aircraft following its route hears nothing about it, all the way to the
// hold line.
func TestAnAircraftOnItsRouteIsLeftAlone(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a2", "d2", "h18")
	assert.True(t, d.state().RouteWatch.Joined)
	assert.Nil(t, d.state().Correction)
}

// An aircraft that turns too early is told at once which taxiway it is on and
// given a route from there, without being stopped.
func TestAWrongTurnIsGivenANewRoute(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a1")
	result, gone := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, correctedOnCharlie, result.Transmission.Text)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	assert.False(t, result.Transmission.StaleAt.IsZero(), "worked out again if it is not said in time")
	assert.Less(t, gone, 90.0, "before it is far past the junction")

	taxi := d.state().Taxi
	require.NotNil(t, taxi)
	assert.Equal(t, []string{"a1", "c1", "c2", "d2", "h18"}, taxi.Path, "from the segment it is on, the way it is rolling")
	require.Len(t, result.Transmission.Elements, 1)
	assert.Equal(t, []string{"C", "E"}, result.Transmission.Elements[0].Taxiways)

	// It is told once, and the rest of the way is the new route.
	require.NoError(t, d.Played(t.Context()))
	rest, _ := d.along(spot{300, 100}, wrongTurns["c2"])
	assert.Nil(t, rest.Transmission)
	d.taxied("c2", "d2", "h18")
}

// The new route is read back like any other instruction, and lit once it has
// been.
func TestACorrectedRouteIsReadBack(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a1")
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	require.NoError(t, d.Played(t.Context()))

	key, owed := d.ReadbackKey(t.Context())
	require.True(t, owed)
	read, err := d.Press(t.Context(), key)
	require.NoError(t, err)
	require.NotNil(t, read.Transmission)
	assert.Contains(t, read.Transmission.Text, "readback correct")
	assert.True(t, d.state().Taxi.ReadBack)
	assert.Nil(t, d.state().Correction, "heard, so there is nothing to go back to")
	guidance, lit, err := d.Guidance(t.Context())
	require.NoError(t, err)
	require.True(t, lit)
	assert.Equal(t, []string{"C", "E"}, guidance.Taxiways)
}

// An aircraft that stops on the wrong taxiway is told without having to go
// further.
func TestAnAircraftThatStopsOnTheWrongTaxiwayIsTold(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a1")
	short, _ := d.along(wrongTurns["a1"], spot{300, 40})
	require.Nil(t, short.Transmission)
	result := d.stopped(spot{300, 40}, 0, 10)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, correctedOnCharlie, result.Transmission.Text)
}

// Going back along its own route is also the wrong way.
func TestAnAircraftGoingBackAlongItsRouteIsTold(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a2", "d2")
	result, gone := d.along(wrongTurns["d2"], wrongTurns["a2"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, you are taxiing the wrong way on Delta, taxi to runway one eight via Delta, Alpha, Charlie, Echo, hold short of runway one eight.",
		result.Transmission.Text)
	assert.Less(t, gone, 100.0)
}

// With no way on ahead, the route starts behind the aircraft. The pilot is told
// once, and not again while turning round.
func TestARouteBehindTheAircraftIsSaidOnce(t *testing.T) {
	d := driving(t, wrongTurnField(func(s *contract.Surface) {
		// Charlie ends where it would have met Echo.
		s.Edges = without(s.Edges, "c2", "d2")
	}), nil)
	d.taxied("gate", "a0", "a1")
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, you are off your route on Charlie, taxi to runway one eight via Charlie, Alpha, Delta, Echo, hold short of runway one eight.",
		result.Transmission.Text)
	assert.Equal(t, []string{"c1", "a1", "a2", "d1", "d2", "h18"}, d.state().Taxi.Path)
	require.NoError(t, d.Played(t.Context()))

	on, _ := d.along(spot{300, 100}, spot{300, 190})
	assert.Nil(t, on.Transmission, "still looking for somewhere to turn")
	assert.True(t, d.state().RouteWatch.TurningRound)
	back, _ := d.along(spot{300, 190}, wrongTurns["a1"])
	assert.Nil(t, back.Transmission)
	assert.False(t, d.state().RouteWatch.TurningRound)
	d.taxied("a1", "a2", "d2", "h18")
}

// Wide corners, late joins, ramps and unnamed pavement are not wrong turns.
func TestWhatIsNotAWrongTurn(t *testing.T) {
	t.Run("a wide corner", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		d.taxied("gate", "a0", "a1")
		for _, leg := range [][2]spot{{{300, 0}, {625, 0}}, {{625, 0}, {625, 60}}, {{625, 60}, {600, 100}}, {{600, 100}, {600, 400}}} {
			result, _ := d.along(leg[0], leg[1])
			assert.Nil(t, result.Transmission)
		}
	})
	t.Run("pavement with no name", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		d.taxied("gate", "a0", "a1", "ramp")
		assert.Nil(t, d.stopped(wrongTurns["ramp"], 180, 10).Transmission)
	})
	t.Run("a ramp off the chart", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		d.taxied("gate", "a0")
		result, _ := d.along(wrongTurns["a0"], spot{-400, 100})
		assert.Nil(t, result.Transmission)
	})
	t.Run("still on the way to the route", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		// Not yet on the route it was given, on a taxiway beside it, and no
		// further from it than when it was sent.
		result, _ := d.along(spot{300, 190}, spot{300, 100})
		assert.Nil(t, result.Transmission)
		assert.False(t, d.state().RouteWatch.Joined)
	})
	t.Run("an instruction it has not heard", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		again, err := d.Pilot(t.Context(), "taxi to runway one eight")
		require.NoError(t, err)
		require.NotNil(t, again.Transmission)
		result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
		assert.Nil(t, result.Transmission)
	})
	t.Run("another channel", func(t *testing.T) {
		d := driving(t, wrongTurnField(), nil)
		d.taxied("gate", "a0", "a1")
		d.Tune(towerChannel)
		result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
		assert.Nil(t, result.Transmission)
	})
}

// A report after a long silence that finds the aircraft on another taxiway
// counts as one report. The correction waits for the next to show it is going
// on.
func TestAGapInTheReportsIsNotDistanceTaxied(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a1")
	d.Advance(time.Minute)
	d.at(spot{300, 150}, 0, 15)
	assert.Nil(t, d.report().Transmission)
	result, _ := d.along(spot{300, 160}, wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
}

// twoDeltas names the first turn Delta too, so either way fits the instruction.
func twoDeltas(s *contract.Surface) {
	for i, edge := range s.Edges {
		if edge.Taxiway == "C" {
			s.Edges[i].Taxiway = "D"
		}
	}
	// Moved further out, so Ground plans the route by the other Delta.
	for i, node := range s.Nodes {
		if node.ID == "c2" {
			at := (&spot{300, 600}).point()
			s.Nodes[i].LatitudeDeg, s.Nodes[i].LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
		}
	}
}

// The pilot is given taxiways, not a path. One who follows the named taxiways
// in order to the same hold line has made no mistake, so Ground moves the
// reserved pavement and the guidance to that way without a word.
func TestAWayThatFitsTheWordsIsTaken(t *testing.T) {
	zones := newAuthority()
	d := driving(t, wrongTurnField(twoDeltas), zones)
	before := d.state().Taxi
	require.Contains(t, before.Path, "a2")
	d.taxied("gate", "a0", "a1")
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c1"])
	require.Nil(t, result.Transmission)

	after := d.state().Taxi
	assert.Equal(t, []string{"a1", "c1", "c2", "d2", "h18"}, after.Path)
	assert.Equal(t, before.Text, after.Text, "the instruction is the one they were given")
	assert.Equal(t, before.ID, after.ID)
	held := zones.placesAt("WRONG", "flight-1")
	assert.Contains(t, held, "segment:c1|c2")
	assert.NotContains(t, held, "segment:a1|a2", "the way it did not take goes back")
}

// Where another aircraft has that pavement, this one is held for traffic, not
// told it is off its route.
func TestAWayThatFitsTheWordsAndIsTakenIsHeld(t *testing.T) {
	zones := newAuthority()
	d := driving(t, wrongTurnField(twoDeltas), zones)
	d.taxied("gate", "a0", "a1")
	zones.give(contract.Segment("WRONG", "other", "c2", "c1"))
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c1"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold position, traffic on Delta.", result.Transmission.Text)
}

// Where traffic blocks the only way on, the aircraft is held with the reason,
// and the taxi follows without a request when the way clears.
func TestAWrongTurnBehindTrafficIsHeld(t *testing.T) {
	zones := newAuthority()
	d := driving(t, wrongTurnField(), zones)
	d.taxied("gate", "a0", "a1")
	blocking := contract.Segment("WRONG", "other", "d2", "c2")
	zones.give(blocking)
	result, gone := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, you are off your route on Charlie, hold position, traffic on Echo.", result.Transmission.Text)
	require.NoError(t, d.Played(t.Context()))

	require.NoError(t, zones.Release(t.Context(), "WRONG", "other"))
	on := d.stopped(spot{300, gone + 10}, 0, 3)
	require.NotNil(t, on.Transmission)
	assert.Contains(t, on.Transmission.Text, "taxi to runway one eight via Charlie, Echo")
}

// Where there is no way on at all, the pilot is told once.
func TestAWrongTurnWithNoWayOnIsUnable(t *testing.T) {
	// A one-way taxiway that ends nowhere.
	d := driving(t, wrongTurnField(func(s *contract.Surface) {
		s.Edges = without(s.Edges, "c2", "d2")
		for i, edge := range s.Edges {
			if edge.Taxiway == "C" {
				s.Edges[i].OneWay = true
			}
		}
	}), nil)
	d.taxied("gate", "a0", "a1")
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c1"])
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable taxi to runway one eight, say intentions.", result.Transmission.Text)
	require.NoError(t, d.Played(t.Context()))
	rest, _ := d.along(wrongTurns["c1"], wrongTurns["c2"])
	assert.Nil(t, rest.Transmission)
}

// A pilot who has transmitted since the turn may be reporting it, so the
// correction waits for that transmission, for a limited time.
func TestACorrectionWaitsForAPilotWhoIsCalling(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a1")
	short, _ := d.along(wrongTurns["a1"], spot{300, 45})
	require.Nil(t, short.Transmission)
	d.Captured(2)
	waited := d.stopped(spot{300, 90}, 0, 7)
	assert.Nil(t, waited.Transmission)
	result := d.stopped(spot{300, 90}, 0, 4)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, correctedOnCharlie, result.Transmission.Text)
}

// A correction that was not heard is undone: the original instruction and its
// pavement stand, and the correction is made again.
func TestACorrectionNotHeardIsMadeAgain(t *testing.T) {
	zones := newAuthority()
	d := driving(t, wrongTurnField(), zones)
	original := d.state().Taxi
	d.taxied("gate", "a0", "a1")
	result, gone := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	_, err := d.Delivery(t.Context(), contract.DeliveryResult{
		TransmissionID: result.Transmission.ID, Reason: contract.DeliveryStale,
	})
	require.NoError(t, err)

	state := d.state()
	require.NotNil(t, state.Taxi, "the pilot still has a taxi")
	assert.Equal(t, original.ID, state.Taxi.ID)
	assert.Equal(t, original.Path, state.Taxi.Path)
	assert.Empty(t, zones.placesAt("WRONG", "flight-1"))

	again, _ := d.along(spot{300, gone + 15}, wrongTurns["c2"])
	require.NotNil(t, again.Transmission)
	assert.Equal(t, correctedOnCharlie, again.Transmission.Text)
	assert.False(t, again.Transmission.OwedSince.IsZero(), "in the place in line the first one had")
}

// A hold that was not heard was not given.
func TestAHoldNotHeardIsNotAHold(t *testing.T) {
	zones := newAuthority()
	d := driving(t, wrongTurnField(), zones)
	d.taxied("gate", "a0", "a1")
	zones.give(contract.Segment("WRONG", "other", "d2", "c2"))
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "hold position")
	_, err := d.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: result.Transmission.ID, Reason: "not heard"})
	require.NoError(t, err)
	state := d.state()
	assert.False(t, state.Held)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, []string{"A", "D", "E"}, state.Taxi.Route)
}

// Past the turn with room before the runway, the aircraft is given a new route
// and not stopped.
func TestAMissedTurnWithRoomIsNotStopped(t *testing.T) {
	d := driving(t, wrongTurnField(), nil)
	d.taxied("gate", "a0", "a2")
	result, gone := d.along(wrongTurns["a2"], spot{1000, 0})
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "you are off your route on Alpha, taxi to runway one eight")
	assert.Less(t, gone, 90.0)
}

// With the runway close beyond the turn, the stop comes before any new route.
func TestTheGuardSpeaksBeforeTheCorrection(t *testing.T) {
	d := driving(t, closeRunway(), nil)
	d.taxied("gate", "a0", "a2")
	result, gone := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold position. Hold short of runway one eight.", result.Transmission.Text)
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category)
	assert.Less(t, gone, 60.0)
	require.NoError(t, d.Played(t.Context()))

	// Still rolling closer to the runway, it is told a second time and no more.
	again, at := d.along(spot{600 + gone + 15, 0}, spot{800, 0})
	require.NotNil(t, again.Transmission)
	assert.Equal(t, result.Transmission.Text, again.Transmission.Text)
	assert.Greater(t, 600+gone+15+at, 735.0, "inside sixty metres of the centreline")
	require.NoError(t, d.Played(t.Context()))
	more, _ := d.along(spot{760, 0}, spot{799, 0})
	assert.Nil(t, more.Transmission)
}

// Once stopped, the aircraft is given its way on. It is not offered to Tower,
// although it is at a hold line for its own runway, because it was not sent to
// that line.
func TestTheWayOnFollowsTheStop(t *testing.T) {
	d := driving(t, closeRunway(), nil)
	d.taxied("gate", "a0", "a2")
	alert, gone := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, alert.Transmission)
	require.NoError(t, d.Played(t.Context()))

	d.at(spot{600 + gone + 10, 0}, 90, 0)
	result := d.report()
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, you are off your route on Alpha, taxi to runway one eight via Alpha, Delta, Echo, hold short of runway one eight.",
		result.Transmission.Text)
	assert.Empty(t, result.Coordination)
	require.NoError(t, d.Played(t.Context()))
	still := d.stopped(spot{600 + gone + 10, 0}, 90, 5)
	assert.Nil(t, still.Transmission)
	assert.Empty(t, d.state().OfferedToTower, "the hold line behind its new route is not where it is going")
}

// An alert the pilot did not hear is said again.
func TestAnAlertNotHeardIsSaidAgain(t *testing.T) {
	d := driving(t, closeRunway(), nil)
	d.taxied("gate", "a0", "a2")
	alert, gone := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, alert.Transmission)
	_, err := d.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: alert.Transmission.ID, Reason: "not heard"})
	require.NoError(t, err)
	again, further := d.along(spot{600 + gone + 15, 0}, spot{800, 0})
	require.NotNil(t, again.Transmission)
	assert.Equal(t, alert.Transmission.Text, again.Transmission.Text)
	assert.Less(t, further, 16.0, "on the next report")
}

// A readback of the stop is not checked against the earlier taxi.
func TestTheStopReadBackIsNotCheckedAgainstTheTaxi(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 18"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"callsign": "TEST123"}},
	}, readback: readBackWrongly("hold_short", "18", "")}
	surface := closeRunway()
	h, err := scenario.New(ground.New(ground.Dependencies{Model: model,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return surface, true, nil })}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "WRONG_GND", Facility: "WRONG", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	d := driven{h, t}
	d.at(wrongTurns["gate"], 0, 0)
	_, err = h.Pilot(t.Context(), "taxi to runway one eight")
	require.NoError(t, err)
	require.NoError(t, h.Played(t.Context()))
	d.taxied("gate", "a0", "a2")
	alert, _ := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, alert.Transmission)
	require.NoError(t, h.Played(t.Context()))
	read, err := h.Pilot(t.Context(), "holding position, TEST123")
	require.NoError(t, err)
	assert.Nil(t, read.Transmission)
}

// A taxiway beside the runway is not a turn toward it.
func TestATaxiwayBesideARunwayIsNotAStop(t *testing.T) {
	d := driving(t, wrongTurnField(func(s *contract.Surface) {
		for i := range s.Runways[0].Ends {
			// Moved to run north a hundred metres west of Charlie.
			at := []spot{{200, 2000}, {200, 80}}[i]
			s.Runways[0].Ends[i].LatitudeDeg = at.point().LatitudeDeg
			s.Runways[0].Ends[i].LongitudeDeg = at.point().LongitudeDeg
		}
	}), nil)
	d.taxied("gate", "a0", "a1")
	result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "hold position")
}

// closeRunway is the field with its runway two hundred metres past Delta.
func closeRunway() contract.Surface {
	return wrongTurnField(func(s *contract.Surface) {
		for i, at := range []spot{{800, 500}, {800, -1500}} {
			s.Runways[0].Ends[i].LatitudeDeg, s.Runways[0].Ends[i].LongitudeDeg = at.point().LatitudeDeg, at.point().LongitudeDeg
		}
		for i, node := range s.Nodes {
			switch node.ID {
			case "a3":
				s.Nodes[i].LongitudeDeg = (&spot{740, 0}).point().LongitudeDeg
			case "h18":
				s.Nodes[i].LongitudeDeg = (&spot{740, 400}).point().LongitudeDeg
			}
		}
	})
}

func without(edges []contract.SurfaceEdge, from, to string) []contract.SurfaceEdge {
	var kept []contract.SurfaceEdge
	for _, edge := range edges {
		if edge.From != from || edge.To != to {
			kept = append(kept, edge)
		}
	}
	return kept
}

// Every language says the reason before the same instruction.
func TestTheReasonIsSaidInThePilotsLanguage(t *testing.T) {
	for language, reason := range map[contract.Language]string{
		contract.LanguageSpanish: "está fuera de su ruta en Charlie",
		contract.LanguageFrench:  "vous avez quitté votre itinéraire sur Charlie",
		contract.LanguageItalian: "siete fuori dal vostro percorso su Charlie",
	} {
		d := driving(t, wrongTurnField(), nil)
		d.Speaking(language)
		d.taxied("gate", "a0", "a1")
		result, _ := d.along(wrongTurns["a1"], wrongTurns["c2"])
		require.NotNil(t, result.Transmission)
		assert.Equal(t, correctedOnCharlie, result.Transmission.Text)
		assert.True(t, strings.HasPrefix(result.Transmission.Spoken, "TEST123, "+reason+", "), result.Transmission.Spoken)
	}
}

// heardAs is a transmission the model reads as one act.
func heardAs(kind string, slots map[string]string) judgementStub {
	return judgementStub{Intent: kind, Confidence: 0.95, Slots: slots}
}

// A pilot who reports missing the turn is given a route from where they are,
// before Ground has seen enough to say so itself, and is not told they are off
// their route.
func TestAPilotWhoSaysTheyMissedTheTurnIsGivenARoute(t *testing.T) {
	const onward = "TEST123, taxi to runway one eight via Charlie, Echo, hold short of runway one eight."
	for name, said := range map[string]judgementStub{
		"we missed our turn":               heardAs("off_route_report", nil),
		"we're lost, request progressive":  heardAs("progressive_request", nil),
		"request new taxi instructions":    heardAs("taxi_request", nil),
		"we missed the turn for one eight": heardAs("off_route_report", map[string]string{"destination": "runway 18"}),
	} {
		t.Run(name, func(t *testing.T) {
			d := drivingSaying(t, wrongTurnField(), nil, said)
			key, owed := d.ReadbackKey(t.Context())
			require.True(t, owed)
			_, err := d.Press(t.Context(), key)
			require.NoError(t, err)
			d.taxied("gate", "a0", "a1")
			quiet, _ := d.along(wrongTurns["a1"], spot{300, 35})
			require.Nil(t, quiet.Transmission)

			result, err := d.Pilot(t.Context(), name)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission, "never silence (ground_taxi_continues)")
			assert.Equal(t, onward, result.Transmission.Text)
			assert.True(t, result.Transmission.RequiresReadback)
			assert.True(t, result.Transmission.StaleAt.IsZero(), "an answer is owed however late it is")
			assert.Equal(t, []string{"a1", "c1", "c2", "d2", "h18"}, d.state().Taxi.Path)

			require.NoError(t, d.Played(t.Context()))
			rest, _ := d.along(spot{300, 50}, wrongTurns["c2"])
			assert.Nil(t, rest.Transmission, "and the watch has nothing to add")
		})
	}
}

// Just past the turn the aircraft is within a few metres of its route but not
// on it.
func TestAPilotJustPastTheTurnIsNotToldToContinue(t *testing.T) {
	d := drivingSaying(t, wrongTurnField(), nil, heardAs("off_route_report", nil))
	d.taxied("gate", "a0", "a2")
	d.at(spot{615, 0}, 90, 5)
	result, err := d.Pilot(t.Context(), "we missed our turn")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, taxi to runway one eight via Alpha, Delta, Echo, hold short of runway one eight.",
		result.Transmission.Text, "back to the turn, which is the only way to the beginning of the runway")
	turning, _ := d.along(spot{615, 0}, spot{700, 0})
	assert.Nil(t, turning.Transmission, "and not told again while they look for somewhere to turn")
}

// A pilot who is on the route after all is told the next part of it, and the
// instruction stands.
func TestAPilotOnTheRouteWhoThinksOtherwiseIsToldToContinue(t *testing.T) {
	d := drivingSaying(t, wrongTurnField(), nil, heardAs("off_route_report", nil))
	d.taxied("gate", "a0", "a1")
	before := d.state().Taxi.ID
	d.at(spot{320, 0}, 90, 10)
	result, err := d.Pilot(t.Context(), "did we miss our turn")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "continue on Alpha")
	assert.Equal(t, before, d.state().Taxi.ID)
}

// A pilot with no taxi instruction has no route to be off.
func TestAPilotOffNoRouteIsAskedWhereTheyAreGoing(t *testing.T) {
	h := complexGround(t, judging("off_route_report", 0.95, nil))
	h.World(at("a2"))
	result, err := h.Pilot(t.Context(), "we're on the wrong taxiway")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// Turning round to a route that Ground knowingly gave behind the aircraft is
// not a wrong turn, and nothing is said while it takes the room it needs.
func TestARouteGivenBehindTheAircraftIsTurnedToInPeace(t *testing.T) {
	turning := func(t *testing.T, runwayEast float64) (driven, func(radius float64) []string) {
		d := drivingSaying(t, wrongTurnField(func(s *contract.Surface) {
			// The runway beside Delta rather than at the end of Alpha.
			s.Edges = without(without(s.Edges, "a2", "a3"), "c2", "d2")
			h18 := (&spot{runwayEast - 45, 400}).point()
			for i := range s.Nodes {
				if s.Nodes[i].ID == "h18" {
					s.Nodes[i].LatitudeDeg, s.Nodes[i].LongitudeDeg = h18.LatitudeDeg, h18.LongitudeDeg
				}
			}
			for i, north := range []float64{500, -1500} {
				at := (&spot{runwayEast, north}).point()
				s.Runways[0].Ends[i].LatitudeDeg, s.Runways[0].Ends[i].LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
			}
		}), nil, heardAs("taxi_request", map[string]string{"destination": "Gate 1"}))
		d.taxied("gate", "a0", "a2", "d1")
		d.at(wrongTurns["d1"], 0, 0)
		back, err := d.Pilot(t.Context(), "taxi back to gate one")
		require.NoError(t, err)
		require.NotNil(t, back.Transmission)
		require.Contains(t, back.Transmission.Text, "taxi to Gate 1 via Delta, Alpha")
		require.NoError(t, d.Played(t.Context()))
		require.Nil(t, d.report().Transmission)
		return d, func(radius float64) (said []string) {
			for turned := 0.0; turned <= 180; turned += 15.4 / radius * 180 / math.Pi {
				sin, cos := math.Sincos(turned * math.Pi / 180)
				d.at(spot{600 + radius*(1-cos), 200 + radius*sin}, turned, 15)
				if result := d.report(); result.Transmission != nil {
					said = append(said, result.Transmission.Text)
				}
			}
			return said
		}
	}

	t.Run("clear of the runway", func(t *testing.T) {
		d, turn := turning(t, 715)
		assert.True(t, d.state().RouteWatch.TurningRound)
		assert.Empty(t, turn(25))
		// Back onto Delta, and the rest of the way.
		d.at(spot{612, 170}, 200, 10)
		assert.Nil(t, d.report().Transmission)
		d.at(spot{600, 140}, 180, 10)
		assert.Nil(t, d.report().Transmission)
		assert.False(t, d.state().RouteWatch.TurningRound, "round, and watched like anybody")
		d.taxied("a2", "a0")
	})
	t.Run("on to the runway", func(t *testing.T) {
		_, turn := turning(t, 680)
		said := turn(25)
		require.NotEmpty(t, said, "how they turn is theirs, and the runway is not")
		assert.Equal(t, "TEST123, hold position. Hold short of runway one eight.", said[0])
	})
}

// Told to hold position short of a runway, an aircraft that has turned back
// onto its route by then is told to go on. One was not, and stood there until
// the day ended.
func TestAnAircraftStoppedAndBackOnItsRouteIsSentOn(t *testing.T) {
	d := driving(t, closeRunway(), nil)
	d.taxied("gate", "a0", "a2")
	alert, _ := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, alert.Transmission)
	require.NoError(t, d.Played(t.Context()))

	on := d.stopped(wrongTurns["a2"], 270, 3)
	require.NotNil(t, on.Transmission)
	assert.Equal(t, "TEST123, continue taxi, hold short of runway one eight.", on.Transmission.Text)
	assert.Equal(t, contract.ElementContinueTaxi, on.Transmission.Elements[0].Kind)

	_, err := d.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: on.Transmission.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	again := d.stopped(wrongTurns["a2"], 270, 3)
	require.NotNil(t, again.Transmission, "not heard, so said again")
	require.NoError(t, d.Played(t.Context()))
	assert.Nil(t, d.stopped(wrongTurns["a2"], 270, 5).Transmission, "and once is enough")
}

// The new route it was to be given may never be heard. It is still holding, so
// it is still owed one.
func TestAStoppedAircraftWhoseCorrectionIsNotHeardIsGivenItAgain(t *testing.T) {
	d := driving(t, closeRunway(), nil)
	d.taxied("gate", "a0", "a2")
	alert, gone := d.along(wrongTurns["a2"], spot{800, 0})
	require.NotNil(t, alert.Transmission)
	require.NoError(t, d.Played(t.Context()))
	where := spot{600 + gone + 10, 0}
	first := d.stopped(where, 90, 1)
	require.NotNil(t, first.Transmission)
	_, err := d.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: first.Transmission.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	again := d.stopped(where, 90, 3)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, first.Transmission.Text, again.Transmission.Text)
}
