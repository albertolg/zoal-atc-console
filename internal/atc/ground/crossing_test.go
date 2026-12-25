package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A runway in the way of a taxi belongs to Tower, and so does the aircraft
// while it crosses. Ground hands the aircraft over and takes it back with the
// taxi unfinished. It never relays Tower's crossing clearance, because that
// would split custody of one clearance between two controllers.

// towerHandsBack is Tower returning the aircraft with the runway behind it.
func towerHandsBack(runway string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": runway, "callsign": "TEST123"})
	return contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleGround,
		Payload: payload,
	}
}

func TestAPilotAskingToCrossIsGivenToTower(t *testing.T) {
	h := askingToCross(t)

	state := groundState(t, h)
	assert.Equal(t, "14", state.OfferedToTower, "offered, and not yet gone")
	assert.Empty(t, state.AwayAtTower, "until Tower says it has them")
}

// Once Tower has accepted, the pilot is sent there. Ground says nothing about
// the crossing itself.
func TestAnAcceptedCrossingHandoffSendsThePilotToTower(t *testing.T) {
	h := askingToCross(t)

	result, err := h.Coordination(context.Background(),
		*towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Tower")
	assert.NotContains(t, result.Transmission.Text, "cross runway")

	state := groundState(t, h)
	assert.Equal(t, "14", state.AwayAtTower, "lent out, and expected back")
	assert.False(t, state.HandedToTower, "a crossing is not a transfer")
}

// On the far side the taxi resumes to its original runway.
func TestAnAircraftHandedBackResumesItsTaxi(t *testing.T) {
	h := awayAtTower(t)

	result, err := h.Coordination(context.Background(), towerHandsBack("14"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.Contains(t, result.Transmission.Text, "continue taxi to runway two five")
	assert.NotContains(t, result.Transmission.Text, "cross runway",
		"the crossing was Tower's and is behind them")

	state := groundState(t, h)
	assert.Empty(t, state.AwayAtTower, "the aeroplane is Ground's again")
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "25", state.Taxi.Destination, "and still going where it was")
}

// A hand-back must name the runway the aircraft was lent out to cross.
func TestAHandBackForAnotherRunwayIsNotActedOn(t *testing.T) {
	h := awayAtTower(t)

	result, err := h.Coordination(context.Background(), towerHandsBack("25"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_no_aircraft_away_at_tower", result.NoActionReason)
	assert.Equal(t, "14", groundState(t, h).AwayAtTower, "still away")
}

// A hand-back for an aircraft that was never lent out is ignored.
func TestAHandBackNobodyWasExpectingIsNotActedOn(t *testing.T) {
	h := atTheHold(t, taxiingToTwoFive())

	result, err := h.Coordination(context.Background(), towerHandsBack("14"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_no_aircraft_away_at_tower", result.NoActionReason)
}

// awayAtTower is an aircraft Tower has accepted to cross runway 14.
func awayAtTower(t *testing.T) *scenario.Harness {
	t.Helper()
	h := askingToCross(t)
	_, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.Equal(t, "14", groundState(t, h).AwayAtTower)
	return h
}

// On the way to Tower the pilot reads back Tower's frequency.
func TestAReadBackOfTheCrossingHandoffIsNotANewCall(t *testing.T) {
	h := awayAtTower(t)

	result, err := h.Pilot(context.Background(), "118.35 test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "ground_handoff_read_back", result.NoActionReason)
}

// If the aircraft is handed back while still on Tower's frequency, the rest of
// the taxi is decided but cannot be said. The pilot's next call to Ground gets
// it.
func TestATaxiResumedOffFrequencyIsSaidOnThePilotsNextCall(t *testing.T) {
	h := atTheHold(t, taxiingToTwoFive(
		judgementStub{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		judgementStub{Intent: "contact", Confidence: 0.95},
	))
	_, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)

	h.Tune(118350000) // on Tower's frequency when Tower gives them back
	back, err := h.Coordination(context.Background(), towerHandsBack("14"))
	require.NoError(t, err)
	assert.Nil(t, back.Transmission)
	require.True(t, groundState(t, h).Taxi.Unspoken)

	h.Tune(groundChannel)
	result, err := h.Pilot(context.Background(), "ground, test one two three, with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "continue taxi to runway two five")
	assert.False(t, groundState(t, h).Taxi.Unspoken)
}

// A continuation the pilot has not heard cannot be read back. A check-in judged
// as a readback of it is answered with the taxi.
func TestACheckInJudgedAReadbackOfAnUnspokenTaxiGetsTheTaxi(t *testing.T) {
	h := atTheHold(t, taxiingToTwoFive(
		judgementStub{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		judgementStub{Intent: "readback", Confidence: 0.95},
	))
	_, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	h.Tune(118350000)
	_, err = h.Coordination(context.Background(), towerHandsBack("14"))
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.Unspoken)

	h.Tune(groundChannel)
	result, err := h.Pilot(context.Background(), "ground, test one two three, with you, taxi on echo")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "negative")
	assert.Contains(t, result.Transmission.Text, "continue taxi to runway two five")
	assert.False(t, groundState(t, h).Taxi.Unspoken)
}

// Tower keeps an aircraft it crossed when the next runway is the one it departs
// from. The taxi is over and Ground says nothing.
func TestAnAircraftKeptByTowerToDepartEndsTheTaxi(t *testing.T) {
	h := awayAtTower(t)

	payload, _ := json.Marshal(map[string]string{
		"runway": "14", "callsign": "TEST123", "purpose": "departure", "destination": "25",
	})
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "tower.taxi_complete", From: contract.RoleTower, To: contract.RoleGround, Payload: payload,
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "the pilot is on Tower and stays there")
	assert.Equal(t, "ground_aircraft_kept_by_tower_to_depart", result.NoActionReason)

	state := groundState(t, h)
	assert.Empty(t, state.AwayAtTower, "not coming back")
	assert.True(t, state.HandedToTower)
}

// After a crossing, a pilot using buttons is offered the check-in, and its
// answer is the rest of the taxi. No hold short report is offered for a hold
// the pilot has not been told about.
func TestTheCheckInAfterACrossingIsOfferedByButton(t *testing.T) {
	ctx := context.Background()
	h := atTheHold(t, taxiingToTwoFive(
		judgementStub{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	))
	_, err := h.Pilot(ctx, "request crossing runway one four")
	require.NoError(t, err)
	_, err = h.Coordination(ctx, *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	h.Tune(118350000)
	_, err = h.Coordination(ctx, towerHandsBack("14"))
	require.NoError(t, err)
	require.True(t, groundState(t, h).Taxi.Unspoken)

	h.Tune(groundChannel)
	menu, offered, err := h.Menu(ctx)
	require.NoError(t, err)
	require.True(t, offered)
	expected, found := menu.Expected()
	require.True(t, found, "a call is expected")
	assert.Equal(t, "crossed_runway", expected.Key)
	assert.Equal(t, "Crossed runway 14", expected.Label)
	assert.Equal(t, "crossed_runway", menu.Items[0].Key, "and offered first")
	_, holdOffered := menu.Offered("holding_short")
	assert.False(t, holdOffered, "no report for a hold the pilot has not been given")

	result, err := h.Press(ctx, "crossed_runway")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "continue taxi to runway two five")
	assert.False(t, groundState(t, h).Taxi.Unspoken)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	_, still := menu.Offered("crossed_runway")
	assert.False(t, still, "checked in once")
}
