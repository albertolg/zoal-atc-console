package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func has27L(runways *authority) (pavement, spot bool) {
	_, pavement = runways.held("KORD", "9R/27L")
	_, spot = runways.held("KORD", contract.LineUpSpot("27L"))
	return pavement, spot
}

// cancelledBehind is a departure cleared for takeoff that then stops behind another.
func cancelledBehind(t *testing.T) (*scenario.Harness, *authority, *contract.Transmission) {
	t.Helper()
	h, runways := towerAt27L(t)
	cleared := ready27L(t, h, seenFrom(ual2297))
	require.Equal(t, clearedFrom27L, cleared.Text)
	require.Nil(t, reportAfter(t, h.World(seenFrom(ual2297, ual751)), time.Second).Transmission,
		"not told two things at once: the clearance has not played yet")
	delivered(t, h, cleared.ID, true)

	moving := ual2297
	moving.GroundspeedKts = 12
	require.Nil(t, reportAfter(t, h.World(seenFrom(moving, ual751)), time.Second).Transmission, "it is still taxiing")

	cancelled := reportAfter(t, h.World(seenFrom(ual2297, ual751)), time.Second)
	require.NotNil(t, cancelled.Transmission)
	require.Equal(t, cancelledTakeoff, cancelled.Transmission.Text)
	return h, runways, cancelled.Transmission
}

// The runway of a departure that cannot go was kept for 90 minutes, from the one in
// front that it was waiting for.
func TestADepartureClearedBehindAnotherIsCancelledAndTheRunwayGoesBack(t *testing.T) {
	h, runways, cancelled := cancelledBehind(t)
	assert.Contains(t, cancelled.Elements, contract.Actionless(contract.ElementHoldPosition))
	pavement, spot := has27L(runways)
	assert.True(t, pavement && spot, "kept until the pilot has heard it")

	delivered(t, h, cancelled.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	pavement, spot = has27L(runways)
	assert.False(t, pavement || spot, "the one in front can have it")

	waiting := reportAfter(t, h, time.Second)
	assert.Equal(t, "tower_held_departure_behind_another", waiting.NoActionReason)

	again := reportAfter(t, h.World(seenFrom(ual2297)), time.Minute)
	require.NotNil(t, again.Transmission, "first in the line now")
	assert.Equal(t, clearedFrom27L, again.Transmission.Text)
	assert.Nil(t, towerState(t, h).HeldShort)
}

// Read back is heard, whatever became of the report that it played.
func TestACancelledTakeoffReadBackIsHeard(t *testing.T) {
	h, runways, _ := cancelledBehind(t)
	result, err := h.Pilot(t.Context(), "cancel takeoff, holding short of two seven left, test one two three")
	require.NoError(t, err)
	require.Nil(t, result.Transmission)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	pavement, spot := has27L(runways)
	assert.False(t, pavement || spot)
}

// One that moves after its clearance was cancelled may not have heard it in time.
func TestTheRunwayIsKeptWhileACancelledDepartureMoves(t *testing.T) {
	h, runways, cancelled := cancelledBehind(t)
	delivered(t, h, cancelled.ID, true)
	moving := ual2297
	moving.GroundspeedKts = 8
	h.World(seenFrom(moving))
	for range 4 {
		require.Nil(t, reportAfter(t, h, time.Minute).Transmission)
		pavement, spot := has27L(runways)
		assert.True(t, pavement && spot)
	}
	airborne := moving
	airborne.OnGround, airborne.GroundspeedKts = false, 160
	gone := reportAfter(t, h.World(seenFrom(airborne)), time.Second)
	require.NotNil(t, gone.Transmission)
	assert.Contains(t, gone.Transmission.Text, "contact Departure")
	pavement, _ := has27L(runways)
	assert.False(t, pavement)
}

// Not heard, it is said again, and the runway is not kept for ever.
func TestACancellationNotHeardIsSaidAgainAndTheRunwayStillGoesBack(t *testing.T) {
	h, runways, cancelled := cancelledBehind(t)
	delivered(t, h, cancelled.ID, false)
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, cancelledTakeoff, again.Transmission.Text)
	pavement, spot := has27L(runways)
	assert.True(t, pavement && spot)

	require.Nil(t, reportAfter(t, h, 2*time.Minute).Transmission, "nothing said whether that one played, and it still may")
	pavement, spot = has27L(runways)
	assert.False(t, pavement || spot)
	require.NotNil(t, reportAfter(t, h, 4*time.Minute).Transmission)
}

// With calls slow, the result of the first comes after it was said again.
func TestADepartureCancellationHeardLateIsHeard(t *testing.T) {
	h, _, cancelled := cancelledBehind(t)
	silentFor(t, h, 5*time.Minute+30*time.Second)
	again := reportAfter(t, h, 30*time.Second).Transmission
	require.NotNil(t, again)
	assert.True(t, cancelled.StaleAt.Before(again.StaleAt.Add(-4*time.Minute)), "the first is no longer in line")
	assert.False(t, again.OwedSince.After(cancelled.OwedSince), "in its place")
	delivered(t, h, cancelled.ID, true)
	silentFor(t, h, 10*time.Minute)
}

// The pilot calling ready again does not make this position forget the runway is
// still to go back.
func TestACallAfterTheCancellationDoesNotKeepTheRunway(t *testing.T) {
	h, runways := towerAt27LHearing(t, judging("departure_request", 0.95, map[string]string{"runway": "27L"}))
	cleared := ready27L(t, h, seenFrom(ual2297))
	delivered(t, h, cleared.ID, true)
	cancelled := reportAfter(t, h.World(seenFrom(ual2297, ual751)), time.Second)
	require.NotNil(t, cancelled.Transmission)
	require.Contains(t, ready27L(t, h, seenFrom(ual2297, ual751)).Text, "hold short of runway two seven left")
	delivered(t, h, cancelled.Transmission.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	pavement, spot := has27L(runways)
	assert.False(t, pavement || spot)
}

// After a cancelled takeoff the next thing said about going onto the runway is a
// takeoff clearance. "Line up" could be taken for the first one again.
func TestNoLineUpAfterACancelledTakeoff(t *testing.T) {
	h, _, cancelled := cancelledBehind(t)
	delivered(t, h, cancelled.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	rolling := seenFrom(ual2297, facingAt(41.983892, -87.8960, 270))
	rolling.Tracks[0].Motion, rolling.Tracks[0].GroundspeedKts, rolling.Tracks[0].GroundTrackDeg = contract.MotionMoving, 90, 270
	waiting := reportAfter(t, h.World(rolling), time.Second)
	require.Nil(t, waiting.Transmission)
	assert.Equal(t, "tower_held_departure_takeoff_cancelled", waiting.NoActionReason)

	cleared := reportAfter(t, h.World(seenFrom(ual2297)), time.Minute)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, clearedFrom27L, cleared.Transmission.Text)
}

// Lined up from the taxiway and stopped behind another, it gives the line-up spot back
// the same way.
func TestALineUpBehindAnotherIsCancelled(t *testing.T) {
	h, runways := towerAt27L(t)
	rolling := seenFrom(ual2297, facingAt(41.983892, -87.8960, 270))
	rolling.Tracks[0].Motion, rolling.Tracks[0].GroundspeedKts, rolling.Tracks[0].GroundTrackDeg = contract.MotionMoving, 90, 270
	lined := ready27L(t, h, rolling)
	require.Contains(t, lined.Text, "line up and wait")
	delivered(t, h, lined.ID, true)
	readsBackLineUp(t, h)

	cancelled := reportAfter(t, h.World(seenFrom(ual2297, ual751)), time.Second)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, cancelledLineUp, cancelled.Transmission.Text)
	delivered(t, h, cancelled.Transmission.ID, true)
	require.Nil(t, reportAfter(t, h, time.Second).Transmission)
	_, spot := has27L(runways)
	assert.False(t, spot)
}

// One that stops at another entry is in nobody's way (T78), and one with nobody in
// front keeps its clearance however long it takes to go.
func TestAClearedDepartureWithNobodyInItsWayKeepsTheRunway(t *testing.T) {
	h, runways := towerAt28R(t, endOf28R(), "departure_request")
	cleared := ready27L(t, h, seenFrom(rpa4393, aal1792))
	require.Contains(t, cleared.Text, "cleared for takeoff")
	delivered(t, h, cleared.ID, true)
	require.Nil(t, reportAfter(t, h.World(seenFrom(rpa4393, aal1792, ual2744)), time.Second).Transmission)
	_, held := runways.held("KORD", "10L/28R")
	assert.True(t, held)
}
