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
	stillCleared27L = "TEST123, you are cleared for takeoff runway two seven left, say intentions."
	leave27L        = "TEST123, cancel takeoff clearance, exit runway two seven left, advise when ready."
	stayShortOf27L  = "TEST123, cancel takeoff clearance, hold position, hold short of runway two seven left, advise when ready."
)

// standingOn27L is an aircraft lined up on 27L that has heard its takeoff clearance, on
// the first report after that.
func standingOn27L(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := clearedOnTheRunway(t)
	delivered(t, h, towerState(t, h).Clearance.ID, true)
	silentFor(t, h, 30*time.Second)
	return h, runways
}

// hears wants this said on a report after that long.
func hears(t *testing.T, h *scenario.Harness, wait time.Duration, text string) *contract.Transmission {
	t.Helper()
	result := reportAfter(t, h, wait)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	require.Equal(t, text, result.Transmission.Text)
	return result.Transmission
}

// tookBack27L is that aircraft having lost its clearance and heard so.
func tookBack27L(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := standingOn27L(t)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, leave27L).ID, true)
	return h, runways
}

func moving(own contract.AircraftState, knots float64) contract.AircraftState {
	own.GroundspeedKts = knots
	return own
}

// AAL1445 was cleared for takeoff on 08R at Miami, read it back and stood there for 35
// minutes. Nothing was said to it, and nobody else left.
func TestADepartureThatDoesNotGoIsAskedAndThenLosesItsClearance(t *testing.T) {
	h, runways := standingOn27L(t)
	silentFor(t, h, time.Minute)
	asked := hears(t, h, 30*time.Second, stillCleared27L)
	assert.Equal(t, []contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, "27L")}, asked.Elements)
	delivered(t, h, asked.ID, true)

	silentFor(t, h, time.Minute)
	cancelled := hears(t, h, 30*time.Second, leave27L)
	assert.Equal(t, []contract.Element{
		contract.Actionless(contract.ElementHoldPosition), contract.OnRunway(contract.ElementVacate, "27L"),
	}, cancelled.Elements)
	assert.Nil(t, towerState(t, h).Clearance)
	assert.Nil(t, towerState(t, h).Standing)
	delivered(t, h, cancelled.ID, true)

	blocked := reportAfter(t, h, time.Second)
	assert.Equal(t, "tower_runway_blocked_by_a_departure", blocked.NoActionReason)
	hold, held := runways.held("KORD", "9R/27L")
	require.True(t, held)
	assert.Equal(t, "blocked", hold.Purpose, "known, and nobody else's while it stands there")
}

// It is not left there in silence, and the runway goes back when it has left.
func TestAnAircraftToldToLeaveTheRunwayIsToldAgainUntilItHas(t *testing.T) {
	h, runways := tookBack27L(t)
	silentFor(t, h, 5*time.Minute+30*time.Second)
	delivered(t, h, hears(t, h, 30*time.Second, leave27L).ID, true)

	h.World(seenFrom(moving(ual436, 8)))
	silentFor(t, h, time.Minute)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)

	h.World(seenFrom(asa583))
	silentFor(t, h, 10*time.Minute)
	pavement, spot := has27L(runways)
	assert.False(t, pavement || spot, "and it is not cleared again before it calls")
}

// Its pilot calls ready, by the button that is expected again, and goes.
func TestADepartureThatLostItsClearanceIsClearedAgainWhenItCalls(t *testing.T) {
	for name, own := range map[string]contract.AircraftState{"on the runway": ual436, "at the hold line": asa583} {
		t.Run(name, func(t *testing.T) {
			h, runways := tookBack27L(t)
			h.World(seenFrom(own))
			reportAfter(t, h, time.Second)
			menu, _, err := h.Menu(t.Context())
			require.NoError(t, err)
			var expected []string
			for _, item := range menu.Items {
				if item.Expected {
					expected = append(expected, item.Key)
				}
			}
			assert.Equal(t, []string{"ready_departure"}, expected)
			result, err := h.Press(t.Context(), "ready_departure")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, clearedFrom27L, result.Transmission.Text)
			hold, _ := runways.held("KORD", "9R/27L")
			assert.Equal(t, "departure", hold.Purpose)
		})
	}
}

// Ready with an arrival on the final, it is told to leave and never to hold short of the
// runway it is on.
func TestOneOnTheRunwayIsNotClearedAgainInFrontOfAnArrival(t *testing.T) {
	h, _ := tookBack27L(t)
	result, err := h.World(arrivingOn27L(ual436)).Press(t.Context(), "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cancel takeoff clearance, exit runway two seven left, landing traffic, advise when ready.", result.Transmission.Text)
}

// arrivingOn27L is that aircraft with an arrival some two miles out behind it.
func arrivingOn27L(own contract.AircraftState) contract.WorldView {
	view := seenFrom(own, facingAt(41.9839, -87.8500, 270))
	track := &view.Tracks[0]
	track.OnGround, track.Motion, track.GroundspeedKts, track.GroundTrackDeg = false, contract.MotionMoving, 140, 270
	return view
}

// There is no time to ask with somebody about to land.
func TestAStandingDepartureLosesItsClearanceToAnArrivalAtOnce(t *testing.T) {
	h, _ := standingOn27L(t)
	h.World(arrivingOn27L(ual436))
	silentFor(t, h, time.Minute)
	hears(t, h, 30*time.Second, "TEST123, cancel takeoff clearance, exit runway two seven left, landing traffic, advise when ready.")
}

// Taxiing onto the runway is going, and so is a roll that has begun. Each starts the
// time again.
func TestADepartureThatMovesIsNotAskedAnything(t *testing.T) {
	h, _ := standingOn27L(t)
	silentFor(t, h, time.Minute)
	for _, knots := range []float64{5, 12, 90} {
		h.World(seenFrom(moving(ual436, knots)))
		silentFor(t, h, 2*time.Minute)
	}
	h.World(seenFrom(ual436))
	silentFor(t, h, 90*time.Second)
	hears(t, h, 30*time.Second, stillCleared27L)
}

// The words wait for the channel, and the aircraft begins to roll. They are dropped,
// and it goes to Departure as if nothing had been taken back.
func TestACancellationIsNotSaidToADepartureThatHasBegunToRoll(t *testing.T) {
	h, runways := standingOn27L(t)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	silentFor(t, h, time.Minute)
	h.Advance(30 * time.Second)
	result, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.LessOrEqual(t, result.Transmission.StaleAt.Sub(result.Transmission.OwedSince), 10*time.Second)

	h.World(seenFrom(moving(ual436, 30)))
	dropped(t, h, result.Transmission.ID)
	silentFor(t, h, time.Minute)
	pavement, _ := has27L(runways)
	assert.True(t, pavement)

	airborne := moving(ual436, 160)
	airborne.OnGround = false
	gone := reportAfter(t, h.World(seenFrom(airborne)), time.Second)
	require.NotNil(t, gone.Transmission)
	assert.Contains(t, gone.Transmission.Text, "contact Departure")
	pavement, _ = has27L(runways)
	assert.False(t, pavement)
}

func dropped(t *testing.T, h *scenario.Harness, id string) {
	t.Helper()
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: id, Reason: contract.DeliveryStale})
	require.NoError(t, err)
}

// Dropped for a busy channel and still standing, each is said from its first place in
// line.
func TestWordsToAStandingDepartureDroppedUnsaidAreSaidAgain(t *testing.T) {
	h, _ := standingOn27L(t)
	silentFor(t, h, time.Minute)
	first := hears(t, h, 30*time.Second, stillCleared27L)
	dropped(t, h, first.ID)
	again := hears(t, h, time.Second, stillCleared27L)
	assert.Equal(t, first.OwedSince, again.OwedSince)
	delivered(t, h, again.ID, true)

	silentFor(t, h, time.Minute)
	first = hears(t, h, 30*time.Second, leave27L)
	dropped(t, h, first.ID)
	again = hears(t, h, time.Second, leave27L)
	assert.Equal(t, first.OwedSince, again.OwedSince)
	assert.Equal(t, 10*time.Second+time.Second, again.StaleAt.Sub(first.OwedSince))
}

// A pilot who answers has the same time again.
func TestAPilotWhoAnswersIsGivenLonger(t *testing.T) {
	h, _ := standingOn27L(t)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	h.Captured(towerState(t, h).PilotTurns + 1)
	silentFor(t, h, 2*time.Minute+30*time.Second)
	hears(t, h, 30*time.Second, leave27L)
}

// At the hold line it had heard that it was cleared, so nobody else has the runway
// before it has heard that it is not.
func TestAtTheHoldLineTheRunwayGoesBackWhenTheCancellationIsHeard(t *testing.T) {
	h, runways := clearedAtTheLine(t)
	delivered(t, h, towerState(t, h).Clearance.ID, true)
	silentFor(t, h, 90*time.Second)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	silentFor(t, h, time.Minute)
	cancelled := hears(t, h, 30*time.Second, stayShortOf27L)
	silentFor(t, h, 5*time.Minute)
	pavement, spot := has27L(runways)
	assert.True(t, pavement && spot)

	delivered(t, h, cancelled.ID, true)
	silentFor(t, h, 10*time.Minute)
	pavement, spot = has27L(runways)
	assert.False(t, pavement || spot)
}

// Speaking gives the pilot longer once, not for as long as they go on speaking.
func TestAPilotWhoKeepsTalkingDoesNotKeepTheRunway(t *testing.T) {
	h, _ := standingOn27L(t)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	for range 5 {
		h.Captured(towerState(t, h).PilotTurns + 1)
		silentFor(t, h, 30*time.Second)
	}
	h.Captured(towerState(t, h).PilotTurns + 1)
	hears(t, h, 30*time.Second, leave27L)
}

// One that has not heard the cancellation was offered "clear of runway", which sends a
// departure back to Ground.
func TestADepartureThatLostItsClearanceIsNotOfferedClearOfTheRunway(t *testing.T) {
	h, _ := clearedAtTheLine(t)
	delivered(t, h, towerState(t, h).Clearance.ID, true)
	silentFor(t, h, 90*time.Second)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stayShortOf27L).ID, false)
	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	assert.True(t, menu.Lists("ready_departure"))
	assert.False(t, menu.Lists("runway_vacated"))
}

// It took off on the clearance it had heard: neither the cancellation nor the clearance
// after it was played. Tower took it for an arrival and never sent it on.
func TestADepartureWhoseLastClearanceWasNotPlayedIsSentToDeparture(t *testing.T) {
	h, _ := clearedAtTheLine(t)
	delivered(t, h, towerState(t, h).Clearance.ID, true)
	silentFor(t, h, 90*time.Second)
	delivered(t, h, hears(t, h, 30*time.Second, stillCleared27L).ID, true)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second, stayShortOf27L).ID, false)
	again, err := h.Press(t.Context(), "ready_departure")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission, again.NoActionReason)
	delivered(t, h, again.Transmission.ID, false)
	require.Nil(t, towerState(t, h).Clearance)

	own := moving(ual436, 160)
	own.OnGround = false
	h.World(seenFrom(own))
	reportAfter(t, h, 30*time.Second)
	assert.Equal(t, string(contract.RoleDeparture), towerState(t, h).HandedTo)
}

// lost28R is UAL723 at the line on Victor six for 28R, with GJS4613 on November beside its
// way out: cleared, stood there, lost the clearance, and calls ready again.
func lost28R(t *testing.T, others ...contract.AircraftState) (*scenario.Harness, *authority, *contract.Transmission) {
	t.Helper()
	h, runways := towerAt28R(t, endOf28R(), "departure_request")
	cleared, err := h.World(seenFrom(ual723, others...)).Pilot(t.Context(), "ready runway two eight right")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	delivered(t, h, cleared.Transmission.ID, true)
	silentFor(t, h, 90*time.Second)
	delivered(t, h, hears(t, h, 30*time.Second, "TEST123, you are cleared for takeoff runway two eight right, say intentions.").ID, true)
	silentFor(t, h, time.Minute)
	delivered(t, h, hears(t, h, 30*time.Second,
		"TEST123, cancel takeoff clearance, hold position, hold short of runway two eight right, advise when ready.").ID, true)
	reportAfter(t, h, 30*time.Second)
	again, err := h.Pilot(t.Context(), "ready runway two eight right")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	return h, runways, again.Transmission
}

// It had 28R for three and a half minutes with GJS4613 across its way. Cleared again as it
// called, it would have it for as long again, and those on Yankee would not go.
func TestADepartureThatLostItsClearanceBesideAnotherLetsTheOthersGoFirst(t *testing.T) {
	h, runways, said := lost28R(t, gjs4613)
	assert.Equal(t, "TEST123, hold short of runway two eight right, traffic departing.", said.Text)
	delivered(t, h, said.ID, true)
	silentFor(t, h, 5*time.Minute)
	assert.False(t, holds28R(runways))
	_, spot := runways.held("KORD", contract.LineUpSpot("28R"))
	assert.False(t, spot, "nor the place on the runway")

	var after time.Duration
	for ; after < 10*time.Minute; after += 30 * time.Second {
		if cleared := reportAfter(t, h, 30*time.Second).Transmission; cleared != nil {
			assert.Contains(t, cleared.Text, "cleared for takeoff")
			break
		}
	}
	assert.InDelta(t, 4, after.Minutes(), 1, "and not for ever, since GJS4613 waits for it to go")
}

func TestADepartureThatLostItsClearanceGoesWhenItsWayIsFree(t *testing.T) {
	h, _, said := lost28R(t, gjs4613)
	delivered(t, h, said.ID, true)
	h.World(seenFrom(ual723))
	cleared := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")

	yankee := facingAt(41.970010, -87.884440, 180)
	_, _, said = lost28R(t, yankee)
	assert.Contains(t, said.Text, "cleared for takeoff", "one on Yankee is not beside its way")
}
