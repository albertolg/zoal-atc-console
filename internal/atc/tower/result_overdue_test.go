package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const (
	linedUp27L          = "TEST123, runway two seven left, line up and wait."
	takenBackTakeoff27L = "TEST123, cancel takeoff clearance, hold position, hold short of runway two seven left."
	takenBackLineUp27L  = "TEST123, hold position, hold short of runway two seven left."
)

// ual436 is where it stood on 27L, recorded, for an hour.
var ual436 = facingAt(41.983893, -87.891091, 270.5)

// behindARoll is a view with a departure on its roll down 27L.
func behindARoll(own contract.AircraftState) contract.WorldView {
	view := seenFrom(own, facingAt(41.983892, -87.8960, 270))
	view.Tracks[0].Motion, view.Tracks[0].GroundspeedKts, view.Tracks[0].GroundTrackDeg = contract.MotionMoving, 90, 270
	return view
}

// silentFor reports the aircraft every 30 seconds and wants nothing said.
func silentFor(t *testing.T, h *scenario.Harness, wait time.Duration) {
	t.Helper()
	for ; wait > 0; wait -= 30 * time.Second {
		require.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)
	}
}

// clearedAtTheLine is a departure at the hold line for 27L, cleared for takeoff, and
// nothing said about whether it heard that.
func clearedAtTheLine(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := towerAt27L(t)
	require.Equal(t, clearedFrom27L, ready27L(t, h, seenFrom(asa583)).Text)
	return h, runways
}

// UAL436 lined up on 27L, was cleared for takeoff, and its cockpit was dropped while
// that was said. Nothing was said to it again, and nobody else left 27L for an hour.
func TestATakeoffClearanceNothingWasHeardOfIsSaidAgainOnTheRunway(t *testing.T) {
	h, runways := towerAt27L(t)
	lined := ready27L(t, h, behindARoll(asa583))
	require.Equal(t, linedUp27L, lined.Text)
	delivered(t, h, lined.ID, true)
	readsBackLineUp(t, h)
	cleared := reportAfter(t, h.World(seenFrom(ual436)), time.Minute)
	require.NotNil(t, cleared.Transmission)
	require.Equal(t, clearedFrom27L, cleared.Transmission.Text)
	first := cleared.Transmission

	silentFor(t, h, 5*time.Minute+30*time.Second)
	kept, _ := runways.held("KORD", "9R/27L")
	assert.True(t, kept.Until.After(first.StaleAt), "it may be about to roll")
	again := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, clearedFrom27L, again.Transmission.Text)
	assert.Equal(t, 4*time.Minute, first.StaleAt.Sub(again.Transmission.OwedSince), "in the first one's place in line")
	assert.Equal(t, 6*time.Minute, again.Transmission.StaleAt.Sub(first.StaleAt), "which left it two minutes ago")

	delivered(t, h, again.Transmission.ID, true)
	assert.True(t, towerState(t, h).Clearance.Heard)
	silentFor(t, h, 5*time.Minute)
}

func TestALateResultIsNotAMissingOne(t *testing.T) {
	h, _ := clearedAtTheLine(t)
	id := towerState(t, h).Clearance.ID
	silentFor(t, h, 5*time.Minute)
	delivered(t, h, id, true)
	silentFor(t, h, 10*time.Minute)
	assert.Equal(t, id, towerState(t, h).Clearance.ID)
}

// Nothing says it did not hear: it is going.
func TestADepartureThatMovesKeepsTheRunwayAndIsToldNothing(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	moving := asa583
	moving.GroundspeedKts = 10
	h.World(seenFrom(moving))
	for range 12 {
		require.Nil(t, reportAfter(t, h, time.Minute).Transmission)
		pavement, _ := has27L(runways)
		assert.True(t, pavement)
	}
}

// Short of the runway it is said once more. Then the runway goes back, and not to
// this aircraft again before it has heard something.
func TestTheRunwayIsNotKeptForADepartureThatNeverHears(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	again := reportAfter(t, h, 6*time.Minute)
	require.NotNil(t, again.Transmission)
	require.Equal(t, clearedFrom27L, again.Transmission.Text)

	cancelled := reportAfter(t, h, 6*time.Minute)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, takenBackTakeoff27L, cancelled.Transmission.Text)
	pavement, spot := has27L(runways)
	assert.True(t, pavement && spot, "until it has had the time to hear that")

	require.Nil(t, reportAfter(t, h, 2*time.Minute).Transmission)
	pavement, spot = has27L(runways)
	assert.False(t, pavement || spot)
	wait := 4 * time.Minute
	for range 5 {
		said := reportAfter(t, h, wait)
		wait = 6*time.Minute - time.Second
		require.NotNil(t, said.Transmission)
		assert.Equal(t, takenBackTakeoff27L, said.Transmission.Text)
		pavement, spot = has27L(runways)
		assert.False(t, pavement || spot)
		waiting := reportAfter(t, h, time.Second)
		assert.Equal(t, "tower_held_departure_has_heard_nothing", waiting.NoActionReason)
		cancelled = said
	}

	delivered(t, h, cancelled.Transmission.ID, true)
	cleared := reportAfter(t, h, time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, clearedFrom27L, cleared.Transmission.Text)
}

func TestTheRunwayIsNotKeptForADepartureThatLeftTheFrequency(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	h.Tune(groundChannel)
	silentFor(t, h, 6*time.Minute)
	pavement, _ := has27L(runways)
	assert.True(t, pavement, "it may still go")
	silentFor(t, h, 2*time.Minute)
	pavement, spot := has27L(runways)
	assert.False(t, pavement || spot)
}

// The first one may have been heard, so a second one that did not play does not give
// the runway back under an aircraft that is going.
func TestASecondClearanceThatDidNotPlayDoesNotGiveTheRunwayBack(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	again := reportAfter(t, h, 6*time.Minute)
	require.NotNil(t, again.Transmission)
	moving := asa583
	moving.GroundspeedKts = 10
	h.World(seenFrom(moving))
	delivered(t, h, again.Transmission.ID, false)
	silentFor(t, h, 5*time.Minute)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)

	stopped := reportAfter(t, h.World(seenFrom(asa583)), time.Second)
	require.NotNil(t, stopped.Transmission)
	assert.Equal(t, takenBackTakeoff27L, stopped.Transmission.Text)
}

// Not said in time because the channel was busy, it is said on the next report and the
// runway stays its own.
func TestATakeoffClearanceTooLateToSayIsSaidAgain(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{
		TransmissionID: towerState(t, h).Clearance.ID, Reason: contract.DeliveryStale,
	})
	require.NoError(t, err)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, clearedFrom27L, again.Transmission.Text)
}

func TestALineUpNothingWasHeardOfIsSaidAgainAndThenTakenBack(t *testing.T) {
	h, runways := towerAt27L(t)
	require.Equal(t, linedUp27L, ready27L(t, h, behindARoll(asa583)).Text)
	h.World(seenFrom(asa583))
	silentFor(t, h, 5*time.Minute+30*time.Second)
	_, spot := has27L(runways)
	assert.True(t, spot, "it may be about to enter")
	again := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, linedUp27L, again.Transmission.Text)

	cancelled := reportAfter(t, h, 6*time.Minute)
	require.NotNil(t, cancelled.Transmission)
	assert.Equal(t, takenBackLineUp27L, cancelled.Transmission.Text)
	reportAfter(t, h, 2*time.Minute)
	_, spot = has27L(runways)
	assert.False(t, spot)
}

// On the runway already, it is told again to wait there, never to hold short.
func TestAnAircraftOnTheRunwayIsNotToldToHoldShortOfIt(t *testing.T) {
	h, _ := towerAt27L(t)
	require.Equal(t, linedUp27L, ready27L(t, h, behindARoll(asa583)).Text)
	h.World(seenFrom(ual436))
	for range 3 {
		again := reportAfter(t, h, 6*time.Minute)
		require.NotNil(t, again.Transmission)
		assert.Equal(t, linedUp27L, again.Transmission.Text)
	}
}

func TestALandingClearanceNothingWasHeardOfIsSaidAgain(t *testing.T) {
	h, runways := ottawa(t, judging("inbound_report", 0.95, map[string]string{"runway": "25"}))
	h.World(at("fivemile25", false))
	result, err := h.Pilot(t.Context(), "inbound runway two five full stop")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "cleared to land")
	silentFor(t, h, 5*time.Minute+30*time.Second)

	busy := reportAfter(t, h.World(withTraffic(at("fivemile25", false), "threshold25", "ACA1")), 30*time.Second)
	require.Nil(t, busy.Transmission, "not while there is traffic on the runway")
	again := reportAfter(t, h.World(at("fivemile25", false)), time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, result.Transmission.Text, again.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}

// UAL1357 was given its takeoff clearance a third time as the second had just played,
// and was in the air before that was said. With calls slow, a result came up to 75
// seconds after the clearance could last have been said.
func TestAClearancePlayedAtTheLastMomentIsNotSaidAgain(t *testing.T) {
	h, _ := clearedAtTheLine(t)
	id := towerState(t, h).Clearance.ID
	silentFor(t, h, 5*time.Minute+30*time.Second)
	delivered(t, h, id, true)
	silentFor(t, h, 10*time.Minute)
}

// Said again, and then the first turns out to have played. The second one's own result
// changes nothing after that.
func TestAnEarlierClearanceThatPlayedLateIsHeard(t *testing.T) {
	for _, played := range []bool{true, false} {
		h, runways := clearedAtTheLine(t)
		first := towerState(t, h).Clearance.ID
		again := reportAfter(t, h, 6*time.Minute)
		require.NotNil(t, again.Transmission)
		delivered(t, h, first, true)
		assert.True(t, towerState(t, h).Clearance.Heard)
		delivered(t, h, again.Transmission.ID, played)
		silentFor(t, h, 10*time.Minute)
		pavement, _ := has27L(runways)
		assert.True(t, pavement)
	}
}

// One transmission reported as played and then as not played does not take the runway
// from an aircraft that has heard its clearance.
func TestAClearanceThatPlayedIsNotWithdrawnByASecondResult(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	id := towerState(t, h).Clearance.ID
	delivered(t, h, id, true)
	delivered(t, h, id, false)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)
	assert.NotNil(t, towerState(t, h).Clearance)
}
