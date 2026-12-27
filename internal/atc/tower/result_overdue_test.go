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
	assert.Len(t, towerState(t, h).HeldShort.Cancelled.Awaiting, 3, "the older ones are forgotten")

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

// When it was said matters only until it is heard. One read back wrong is said again,
// and nothing being heard of that one still counts from when it was said.
func TestAClearanceSaidAgainAfterItWasHeardIsWaitedForAnew(t *testing.T) {
	h, _, clearance := clearedForTakeoffSaying(t, readBackWrongly("runway", "25", "07"),
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "07"}})
	require.NotZero(t, clearance.SaidAt)
	delivered(t, h, clearance.ID, true)
	assert.Zero(t, towerState(t, h).Clearance.SaidAt)
	silentFor(t, h, 10*time.Minute)

	_, err := h.Pilot(t.Context(), "runway zero seven cleared for takeoff")
	require.NoError(t, err)
	again := towerState(t, h).Clearance
	require.NotEqual(t, clearance.ID, again.ID)
	require.False(t, again.Heard)
	require.NotZero(t, again.SaidAt)
	silentFor(t, h, 5*time.Minute+30*time.Second)
	said := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "cleared for takeoff")
	delivered(t, h, said.Transmission.ID, true)
	assert.Zero(t, towerState(t, h).Clearance.OwedSince)
	silentFor(t, h, 10*time.Minute)
}

// linedUpUnheard and clearedOnTheRunway are an aircraft on 27L whose last clearance
// nothing is known of.
func linedUpUnheard(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := towerAt27L(t)
	require.Equal(t, linedUp27L, ready27L(t, h, behindARoll(asa583)).Text)
	return h.World(seenFrom(ual436)), runways
}

func clearedOnTheRunway(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := towerAt27L(t)
	delivered(t, h, ready27L(t, h, behindARoll(asa583)).ID, true)
	readsBackLineUp(t, h)
	cleared := reportAfter(t, h.World(seenFrom(ual436)), time.Minute)
	require.NotNil(t, cleared.Transmission)
	require.Equal(t, clearedFrom27L, cleared.Transmission.Text)
	return h, runways
}

// An aircraft on the runway that nothing is heard from is told every six minutes for as
// long as that lasts. Only the last three transmissions are remembered, and the runway
// is still its own.
func TestOnTheRunwayTheLastThreeTransmissionsAreRemembered(t *testing.T) {
	for name, cleared := range map[string]struct {
		set  func(*testing.T) (*scenario.Harness, *authority)
		said string
	}{
		"takeoff": {clearedOnTheRunway, clearedFrom27L},
		"line up": {linedUpUnheard, linedUp27L},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := cleared.set(t)
			said := []string{towerState(t, h).Clearance.ID}
			for range 5 {
				silentFor(t, h, 5*time.Minute+30*time.Second)
				again := reportAfter(t, h, 30*time.Second)
				require.NotNil(t, again.Transmission)
				require.Equal(t, cleared.said, again.Transmission.Text)
				said = append(said, again.Transmission.ID)
			}
			standing := towerState(t, h).Clearance
			assert.Equal(t, said[5], standing.ID)
			assert.Equal(t, said[3:5], standing.Earlier)

			delivered(t, h, said[2], true)
			assert.False(t, towerState(t, h).Clearance.Heard, "too long ago to be remembered")
			delivered(t, h, said[5], false)
			require.NotNil(t, towerState(t, h).Clearance, "one of the others may have been heard")
			pavement, spot := has27L(runways)
			assert.True(t, pavement || spot)

			delivered(t, h, said[3], true)
			assert.True(t, towerState(t, h).Clearance.Heard)
		})
	}
}

// askedAgain27L is a departure at the hold line whose pilot asks again for the clearance
// it was just given, and both transmissions of it.
func askedAgain27L(t *testing.T, view contract.WorldView) (h *scenario.Harness, runways *authority, first, second string) {
	t.Helper()
	h, runways = towerAt27LHearing(t, judging("departure_request", 0.95, map[string]string{"runway": "27L"}))
	given := ready27L(t, h, view)
	silentFor(t, h, time.Minute)
	repeated := ready27L(t, h, view)
	require.Equal(t, given.Text, repeated.Text)
	require.NotEqual(t, given.ID, repeated.ID)
	require.Equal(t, given.ID, towerState(t, h).Clearance.ID, "it is the same clearance")
	return h, runways, given.ID, repeated.ID
}

// The one said because the pilot asked is as good as the first.
func TestAClearanceHeardWhenAskedForAgainIsHeard(t *testing.T) {
	for name, view := range map[string]contract.WorldView{
		"takeoff": seenFrom(asa583), "line up": behindARoll(asa583),
	} {
		t.Run(name, func(t *testing.T) {
			h, runways, first, second := askedAgain27L(t, view)
			delivered(t, h, first, false)
			require.NotNil(t, towerState(t, h).Clearance, "it may still hear the other")
			pavement, spot := has27L(runways)
			assert.True(t, pavement || spot)
			silentFor(t, h, time.Minute)

			delivered(t, h, second, true)
			assert.True(t, towerState(t, h).Clearance.Heard)
		})
	}
}

// With neither played it is said again on the next report, and the runway is not given
// back in between.
func TestAClearanceAskedForAgainAndNeverPlayedIsSaidAgain(t *testing.T) {
	h, runways, first, second := askedAgain27L(t, seenFrom(asa583))
	delivered(t, h, first, false)
	delivered(t, h, second, false)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)
	again := reportAfter(t, h, time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, clearedFrom27L, again.Transmission.Text)
	assert.Equal(t, []string{first, second}, towerState(t, h).Clearance.Earlier)
}

// With no result at all it is said again when the one the pilot asked for can no longer
// be in line, and not while it can.
func TestAClearanceAskedForAgainIsWaitedForFromThen(t *testing.T) {
	h, _, _, _ := askedAgain27L(t, seenFrom(asa583))
	silentFor(t, h, 5*time.Minute+30*time.Second)
	again := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, clearedFrom27L, again.Transmission.Text)
}
