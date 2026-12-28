package ground_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A taxi that crosses another runway carries two runways: the hold short and
// the destination. Reaching either one, by the pilot's report or by observed
// position, must offer the aircraft to Tower.

// acrossToTwoFive taxis an aircraft to runway 25 with runway 14 in the way, so
// its first hold short is not its destination.
func acrossToTwoFive(t *testing.T, later ...judgementStub) *scenario.Harness {
	t.Helper()
	h := atTheHold(t, taxiingToTwoFive(later...))
	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	require.Equal(t, "25", state.Taxi.Destination)
	require.Equal(t, "14", state.Taxi.HoldShort, "with another runway in the way")
	return h
}

// Holding short of the destination runway completes the taxi, and the aircraft
// is Tower's.
func TestReportingTheDestinationRunwayOffersTheAircraftToTower(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
	})

	h.World(at("hold25"))
	result, err := h.Pilot(context.Background(), "holding short runway two five, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "nothing is said until Tower has taken it")
	assert.NotContains(t, result.NoActionReason, "roger")

	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "ground.handoff", result.Coordination[0].Kind)
	assert.Equal(t, contract.RoleTower, result.Coordination[0].To)
	assert.Equal(t, "25", groundState(t, h).OfferedToTower)
}

// Tower's acceptance is what sends the pilot to Tower's frequency.
func TestTheDestinationHandoffCompletesTheTaxi(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
	})
	h.World(at("hold25"))
	_, err := h.Pilot(context.Background(), "holding short runway two five, test one two three")
	require.NoError(t, err)

	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// At a simulated O'Hare "contact Tower" was not heard. Ground had handed the aircraft
// over and said no more, and it stood at the runway for an hour with others behind it.
func TestAnAircraftThatNeverCallsTowerIsToldAgain(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "25"},
	})
	h.World(at("hold25"))
	_, err := h.Pilot(t.Context(), "holding short runway two five, test one two three")
	require.NoError(t, err)
	sent, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	report := func() *contract.Transmission {
		result, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return result.Transmission
	}

	h.Advance(90 * time.Second)
	assert.Nil(t, report(), "the call may still be waiting for the channel")
	require.NoError(t, h.Played(t.Context()))
	h.Advance(30 * time.Second)
	assert.Nil(t, report(), "time to change frequency")
	h.Advance(time.Minute)
	again := report()
	require.NotNil(t, again, "heard, and still here")
	assert.Contains(t, again.Text, "contact Tower")
	assert.False(t, again.StaleAt.IsZero(), "not said once it is late")

	_, err = h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: again.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	h.Advance(3 * time.Second)
	again = report()
	require.NotNil(t, again, "not said, so due again at once")
	assert.Contains(t, again.Text, "contact Tower")
	require.NoError(t, h.Played(t.Context()))
	h.Advance(2 * time.Minute)
	require.NotNil(t, report(), "the one never said does not count")
	require.NoError(t, h.Played(t.Context()))
	h.Advance(time.Minute)
	assert.Nil(t, report(), "twice is enough")
}

// sentToCross is an aircraft that has heard "contact Tower" to cross 14/32.
func sentToCross(t *testing.T) *scenario.Harness {
	t.Helper()
	h := acrossToTwoFive(t, judgementStub{
		Intent: "crossing_request", Confidence: 0.96, Slots: map[string]string{"runway": "14"},
	})
	_, err := h.Pilot(t.Context(), "request crossing runway one four, test one two three")
	require.NoError(t, err)
	sent, err := h.Coordination(t.Context(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	require.NoError(t, h.Played(t.Context()))
	require.Equal(t, "14", groundState(t, h).HandedRunway)
	return h
}

// A pilot seen on Tower's channel heard the call. Back here with the crossing
// unfinished, they are not sent to Tower for it again.
func TestAPilotWhoHasBeenToTowerIsNotToldAgain(t *testing.T) {
	h := sentToCross(t)
	h.Tune(towerChannel)
	h.Advance(20 * time.Second)
	_, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assertHandoffForgotten(t, h)
	assert.Equal(t, "14", groundState(t, h).AwayAtTower, "still Tower's to cross")

	h.Tune(groundChannel)
	for range 6 {
		h.Advance(time.Minute)
		result, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission)
	}
}

// Another channel is not the one they were sent to, so they are told again when
// they are back.
func TestAPilotOnAnotherChannelHasNotBeenToTower(t *testing.T) {
	h := sentToCross(t)
	h.Tune(towerChannel + 25000)
	h.Advance(time.Minute)
	_, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.Tune(groundChannel)
	h.Advance(3 * time.Second)
	again, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "contact Tower")
}

func TestTheHandoffIsForgottenWhenTowerGivesTheAircraftBack(t *testing.T) {
	h := sentToCross(t)
	_, err := h.Coordination(t.Context(), *towerSays("tower.handoff", "14"))
	require.NoError(t, err)
	assertHandoffForgotten(t, h)
}

func TestTheHandoffIsForgottenAfterTheLastRepeat(t *testing.T) {
	h := sentToCross(t)
	for range 2 {
		h.Advance(time.Minute)
		again, err := h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NotNil(t, again.Transmission)
		require.NoError(t, h.Played(t.Context()))
	}
	assertHandoffForgotten(t, h)
}

func assertHandoffForgotten(t *testing.T, h *scenario.Harness) {
	t.Helper()
	state := groundState(t, h)
	assert.Empty(t, state.HandedRunway)
	assert.Zero(t, state.HandedAt)
	assert.Zero(t, state.HandoffRepeats)
	assert.Empty(t, state.HandedID)
}

// A report at the intermediate hold short is a crossing, not a departure.
func TestReportingTheHoldShortIsStillACrossing(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "14"},
	})

	result, err := h.Pilot(context.Background(), "holding short runway one four, test one two three")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "crossing")
}

// Observed position must reach the same conclusion as the pilot's report.
func TestGroundSeesTheAircraftReachItsDepartureRunway(t *testing.T) {
	h := acrossToTwoFive(t)

	// Past the runway that was in the way, stopped at its destination runway.
	h.World(at("hold25"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "25", groundState(t, h).OfferedToTower,
		"offered for departure without waiting to be told")
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "departure")
}

// Still short of the runway in the way, the aircraft is offered for a crossing.
func TestGroundStillSeesTheRunwayInTheWayFirst(t *testing.T) {
	h := acrossToTwoFive(t)

	h.World(at("hold14"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, handoffPurpose(t, result.Coordination[0]), "crossing")
}

// A report about a runway this taxi does not involve is only acknowledged,
// never turned into a handoff.
func TestAReportAboutAnotherRunwayIsStillOnlyAcknowledged(t *testing.T) {
	h := acrossToTwoFive(t, judgementStub{
		Intent: "hold_short_report", Confidence: 0.96, Slots: map[string]string{"runway": "07"},
	})

	result, err := h.Pilot(context.Background(), "holding short runway zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger")
	assert.Empty(t, groundState(t, h).OfferedToTower)
}

// handoffPurpose is the purpose Ground gave Tower with the handoff.
func handoffPurpose(t *testing.T, event contract.CoordinationEffect) string {
	t.Helper()
	var payload struct{ Purpose string }
	require.NoError(t, json.Unmarshal(event.Payload, &payload))
	return payload.Purpose
}
