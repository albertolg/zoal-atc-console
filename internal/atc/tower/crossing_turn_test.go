package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The end of Miami's 08R, where departures lined up one after another for twelve minutes
// while AAL2560 waited to cross in the middle of it.
var (
	atTheEnd  = facingAt(25.799850, -80.301200, 356)
	inTheLine = facingAt(25.802380, -80.279656, 176) // At the hold line on Lima niner.
)

// on08R is the picture with a departure on 08R: rolling, or stopped where it lined up.
func on08R(own contract.AircraftState, knots float64, others ...contract.AircraftState) contract.WorldView {
	view := seenFrom(own, others...)
	track := contract.Track{
		ID: "track-AHEAD", Class: contract.TrackParticipant, Callsign: "AHEAD", LatitudeDeg: 25.800794, LongitudeDeg: -80.299156,
		OnGround: true, Motion: contract.MotionStopped, GroundspeedKts: knots, GroundTrackDeg: 87,
	}
	if knots > 0 {
		track.Motion, track.LatitudeDeg, track.LongitudeDeg = contract.MotionMoving, 25.801031, -80.293425
	}
	view.Tracks = append(view.Tracks, track)
	return view
}

func miamiTower(t *testing.T, runways *authority, flight, intent string) *scenario.Harness {
	t.Helper()
	return working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: judging(intent, 0.95, map[string]string{"runway": "8R"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return linesFor08R(), true, nil
		}),
		Runways: runways, Stations: stations(),
	}).Flight(contract.FlightView{ID: flight, Callsign: flight}).Tune(towerChannel)
}

// refusedFor is an aircraft refused its crossing this long, reporting all the while.
func refusedFor(t *testing.T, runways *authority, flight string, view contract.WorldView, wait time.Duration) *scenario.Harness {
	t.Helper()
	h := miamiTower(t, runways, flight, "crossing_request")
	_, err := h.Coordination(t.Context(), lentToCross("8R", "gate"))
	require.NoError(t, err)
	require.Contains(t, checksIn(t, h.World(view)).Transmission.Text, "hold short")
	keepsReporting(t, h, wait)
	return h
}

func keepsReporting(t *testing.T, h *scenario.Harness, wait time.Duration) {
	t.Helper()
	for ; wait > 0; wait -= 10 * time.Second {
		require.Nil(t, reportAfter(t, h, 10*time.Second).Transmission)
	}
}

// ready is what a departure at the end of 08R is told after so long.
func ready(t *testing.T, runways *authority, view contract.WorldView, after time.Duration) (*scenario.Harness, string) {
	t.Helper()
	h := miamiTower(t, runways, "DEP1", "departure_request")
	h.Advance(after)
	result, err := h.World(view).Pilot(t.Context(), "ready for departure, runway eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

func TestACrossingRefusedForFiveMinutesGoesBeforeTheNextDeparture(t *testing.T) {
	runways := newAuthority()
	refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 4*time.Minute)
	_, said := ready(t, runways, on08R(atTheEnd, 100), 4*time.Minute)
	assert.Contains(t, said, "line up and wait", "not its turn yet")

	runways = newAuthority()
	crosser := refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 5*time.Minute)
	departure, said := ready(t, runways, on08R(atTheEnd, 100), 5*time.Minute)
	assert.Equal(t, "DEP1, hold short of runway zero eight right, traffic crossing.", said)

	assert.Nil(t, reportAfter(t, departure.World(seenFrom(atTheEnd)), 2*time.Second).Transmission, "the runway is free, and it waits")
	given := reportAfter(t, crosser.World(seenFrom(inTheLine)), 10*time.Second)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "cross runway zero eight right")
	assert.Zero(t, towerState(t, crosser).Crossing.TurnUntil)

	require.NoError(t, runways.Release(t.Context(), "KMIA", "8R/26L", "CROSS1"))
	next := reportAfter(t, departure, time.Minute)
	require.NotNil(t, next.Transmission, "without calling again")
	assert.Contains(t, next.Transmission.Text, "cleared for takeoff")
}

func TestADepartureLinedUpGoesBeforeACrossingWithItsTurn(t *testing.T) {
	runways := newAuthority()
	departure, said := ready(t, runways, on08R(atTheEnd, 100), 4*time.Minute)
	require.Contains(t, said, "line up and wait")
	refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 5*time.Minute)
	_, turn := runways.held("KMIA crossing turn", "8R/26L")
	require.True(t, turn)

	linedUp := facingAt(25.800794, -80.299156, 87)
	departure.Advance(time.Minute)
	result, err := departure.World(seenFrom(linedUp)).Pilot(t.Context(), "ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

func TestATurnNotUsedIsOver(t *testing.T) {
	runways := newAuthority()
	crosser := refusedFor(t, runways, "CROSS1", on08R(inTheLine, 0), 5*time.Minute)
	departure, said := ready(t, runways, on08R(atTheEnd, 100), 5*time.Minute)
	require.Contains(t, said, "traffic crossing")

	keepsReporting(t, crosser, 3*time.Minute)
	_, turn := runways.held("KMIA crossing turn", "8R/26L")
	assert.False(t, turn, "three minutes at most")
	next := reportAfter(t, departure, 3*time.Minute)
	require.NotNil(t, next.Transmission)
	assert.Contains(t, next.Transmission.Text, "line up and wait")

	keepsReporting(t, crosser, 4*time.Minute+50*time.Second)
	_, turn = runways.held("KMIA crossing turn", "8R/26L")
	assert.False(t, turn, "it waits five minutes again")
	keepsReporting(t, crosser, 10*time.Second)
	_, turn = runways.held("KMIA crossing turn", "8R/26L")
	assert.True(t, turn)
}

// N74VZ stood at Miami's 08R for 106 minutes, most of them with somebody beyond the
// runway. It would have stopped the departures for nothing.
func TestACrossingThatCouldNotBeGivenHasNoTurn(t *testing.T) {
	beyond := facingAt(25.80216, -80.27964, 177)
	for name, view := range map[string]contract.WorldView{
		"no room beyond":      on08R(n74vz, 100, beyond),
		"an arrival coming":   turningOff(on08R(n74vz, 100)),
		"behind another":      on08R(eny3640, 100, n74vz),
		"behind one to leave": on08R(facingAt(25.799300, -80.301200, 356), 100, atTheEnd),
	} {
		t.Run(name, func(t *testing.T) {
			runways := newAuthority()
			refusedFor(t, runways, "CROSS1", view, 6*time.Minute)
			_, turn := runways.held("KMIA crossing turn", "8R/26L")
			assert.False(t, turn)
			_, said := ready(t, runways, on08R(atTheEnd, 100), 6*time.Minute)
			assert.Contains(t, said, "line up and wait")
		})
	}
	t.Run("the runway given to an arrival", func(t *testing.T) {
		runways := newAuthority()
		_, _, err := runways.Hold(t.Context(), contract.RunwayHold{
			Facility: "KMIA", Runway: "8R/26L", FlightID: "ARR1", Purpose: "arrival", Until: noon.Add(time.Hour)})
		require.NoError(t, err)
		refusedFor(t, runways, "CROSS1", seenFrom(inTheLine), 6*time.Minute)
		_, turn := runways.held("KMIA crossing turn", "8R/26L")
		assert.False(t, turn)
	})
}

func TestATurnEndsWithTheReportsOfTheAircraft(t *testing.T) {
	runways := newAuthority()
	refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 5*time.Minute)
	_, said := ready(t, runways, on08R(atTheEnd, 100), 5*time.Minute+20*time.Second)
	assert.Contains(t, said, "line up and wait")
}

func TestTheNextCrossingLetsDeparturesGoFirst(t *testing.T) {
	runways := newAuthority()
	first := refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 5*time.Minute)
	given := reportAfter(t, first.World(seenFrom(inTheLine)), 10*time.Second)
	require.Contains(t, given.Transmission.Text, "cross runway")
	require.NoError(t, runways.Release(t.Context(), "KMIA", "8R/26L", "CROSS1"))

	refusedFor(t, runways, "CROSS2", on08R(n74vz, 100), 8*time.Minute)
	_, turn := runways.held("KMIA crossing turn", "8R/26L")
	assert.False(t, turn, "the last turn began less than six minutes ago")
}

func TestADepartureInAnEmergencyDoesNotWaitForACrossing(t *testing.T) {
	runways := newAuthority()
	refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 5*time.Minute)
	model := &speaking{turns: []judgementStub{
		{Intent: "distress", Confidence: 0.95, Slots: map[string]string{"problem": "medical"}},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "8R"}},
	}}
	h := working(t, "KMIA", "KMIA_TWR", tower.Dependencies{
		Model: model, Runways: runways, Stations: stations(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return linesFor08R(), true, nil
		}),
	}).Flight(contract.FlightView{ID: "DEP1", Callsign: "DEP1"}).Tune(towerChannel)
	h.Advance(5 * time.Minute)
	_, err := h.World(seenFrom(atTheEnd)).Pilot(t.Context(), "mayday")
	require.NoError(t, err)
	result, err := h.Pilot(t.Context(), "ready, runway eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

// waitsForTheWay is one whose turn has begun, with the way beyond the runway given back to
// Ground, and a departure told to wait for it. The departure on the runway has just gone.
func waitsForTheWay(t *testing.T) (crosser, departure *scenario.Harness, asked *contract.CoordinationEffect) {
	t.Helper()
	runways := newAuthority()
	crosser = miamiTower(t, runways, "CROSS1", "crossing_request")
	lent := lentToCross("8R", "gate")
	lent.FromStation = "KMIA_GND"
	_, err := crosser.Coordination(t.Context(), lent)
	require.NoError(t, err)
	require.Contains(t, checksIn(t, crosser.World(on08R(inTheLine, 100))).Transmission.Text, "hold short")
	keepsReporting(t, crosser, 5*time.Minute)
	departure, said := ready(t, runways, on08R(atTheEnd, 100), 5*time.Minute)
	require.Equal(t, "DEP1, hold short of runway zero eight right, traffic crossing.", said)

	free := reportAfter(t, crosser.World(seenFrom(inTheLine)), 2*time.Second)
	require.Nil(t, free.Transmission)
	require.Len(t, free.Coordination, 1)
	require.Equal(t, "tower.way_beyond_wanted", free.Coordination[0].Kind)
	return crosser, departure.World(seenFrom(atTheEnd)), &free.Coordination[0]
}

// ENY3798 was told to hold short for GJS4183 crossing 28R. 20 seconds later the runway was
// free, Ground was asked for the way beyond, and in the same second ENY3798 was lined up.
func TestATurnIsKeptWhileGroundIsAskedForTheWayBeyond(t *testing.T) {
	crosser, departure, asked := waitsForTheWay(t)
	assert.Nil(t, reportAfter(t, departure, 3*time.Second).Transmission, "it is still the crossing's turn")

	keepsReporting(t, crosser, 40*time.Second)
	given, err := crosser.Coordination(t.Context(), contract.CoordinationEvent{
		Kind: "ground.way_beyond_held", From: contract.RoleGround, To: contract.RoleTower, Payload: asked.Payload,
	})
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	assert.Contains(t, given.Transmission.Text, "cross runway zero eight right")
}

func TestATurnDoesNotWaitLongForAWayBeyondThatStaysTaken(t *testing.T) {
	crosser, departure, _ := waitsForTheWay(t)
	keepsReporting(t, crosser, 80*time.Second)
	assert.Nil(t, reportAfter(t, departure, 80*time.Second).Transmission)
	keepsReporting(t, crosser, 20*time.Second)
	next := reportAfter(t, departure, 20*time.Second)
	require.NotNil(t, next.Transmission)
	assert.Contains(t, next.Transmission.Text, "runway zero eight right")
}

// Nothing departs from Denver's 35L, and eight turns began there while an arrival rolled out.
func TestAnArrivalRollingOutBeginsNoTurn(t *testing.T) {
	runways := newAuthority()
	_, _, err := runways.Hold(t.Context(), contract.RunwayHold{
		Facility: "KMIA", Runway: "8R/26L", FlightID: "ARR1", Purpose: "arrival", Until: noon.Add(time.Hour)})
	require.NoError(t, err)
	crosser := refusedFor(t, runways, "CROSS1", on08R(inTheLine, 100), 6*time.Minute)
	_, turn := runways.held("KMIA crossing turn", "8R/26L")
	assert.False(t, turn)

	require.NoError(t, runways.Release(t.Context(), "KMIA", "8R/26L", "ARR1"))
	keepsReporting(t, crosser, 10*time.Second)
	_, turn = runways.held("KMIA crossing turn", "8R/26L")
	assert.True(t, turn, "a departure has it now")
	_, held := runways.held("KMIA", "8R/26L")
	assert.False(t, held, "asking who has the runway does not take it")
}

func TestWhyACrossingWaitsIsWrittenDown(t *testing.T) {
	for why, view := range map[string]contract.WorldView{
		"tower_held_crossing_occupied":       on08R(inTheLine, 100),
		"tower_held_crossing_behind_another": seenFrom(eny3640, n74vz),
	} {
		h := refusedFor(t, newAuthority(), "CROSS1", view, 10*time.Second)
		assert.Equal(t, why, reportAfter(t, h, 10*time.Second).NoActionReason)
	}
}
