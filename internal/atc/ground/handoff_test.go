package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A transfer of communications comes after the receiving controller has
// accepted the aircraft (FAA JO 7110.65 2-1-14).

// atTheHoldShort taxis an aircraft to its departure runway and reports it
// there, which is what offers it to Tower.
func atTheHoldShort(t *testing.T) *scenario.Harness {
	t.Helper()
	h := complexGround(t, departingFrom14())
	offered := taxiToHold14(t, h)
	require.Nil(t, offered.Transmission, "nothing is said until somebody has agreed to take it")
	require.Equal(t, "14", groundState(t, h).OfferedToTower)
	return h
}

// departingFrom14 reads a pilot's first call as asking to taxi to runway 14
// and the second as holding short of it.
func departingFrom14() *speaking {
	return &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}}
}

// taxiToHold14 has a pilot at the gate ask for runway 14 and report holding
// short of it, and returns what Ground made of the report.
func taxiToHold14(t *testing.T, h *scenario.Harness) atcruntime.Result {
	t.Helper()
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway one four")
	require.NoError(t, err)

	h.World(at("hold14"))
	reported, err := h.Pilot(context.Background(), "holding short of runway one four, test one two three")
	require.NoError(t, err)
	return reported
}

// takenByTower is what Ground says once Tower takes the aircraft offered to it
// at runway 14: the aircraft is offered first, and the transfer is what
// Tower's acceptance produces.
func takenByTower(t *testing.T, h *scenario.Harness) *contract.Transmission {
	t.Helper()
	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission,
		"Tower agreed to take this aeroplane, and the pilot has to be told")
	return result.Transmission
}

func TestTowerIsAskedBeforeThePilotIsTold(t *testing.T) {
	h := atTheHoldShort(t)

	state := groundState(t, h)
	assert.False(t, state.HandedToTower, "offered is not handed over")
	assert.NotNil(t, state.Taxi, "and the aircraft is still Ground's until it is")
}

func TestTowerTakingTheAircraftIsWhatSendsThePilot(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// Tower may not answer, for example where the facility hosts none. The wait is
// short, and when it runs out the aircraft is sent.
func TestNobodyAnsweringStillSendsTheAircraft(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// If Tower refuses, the aircraft stays at the hold short. The pilot is told
// nothing, because they were never told they were going anywhere.
func TestTowerRefusingLeavesTheAircraftWhereItIs(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_refused", "14"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)

	state := groundState(t, h)
	assert.False(t, state.HandedToTower)
	assert.Empty(t, state.OfferedToTower, "the offer is over, and was not taken")
}

// An acceptance must name the runway the aircraft was offered for.
func TestAnAnswerAboutAnotherRunwayMovesNobody(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.False(t, groundState(t, h).HandedToTower)
}

// Coordination is delivered at least once, so a repeated acceptance must not
// send the pilot to Tower twice.
func TestAcceptingTwiceSendsTheAircraftOnce(t *testing.T) {
	h := atTheHoldShort(t)

	first, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	again, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
}

// The timer does not send an aircraft that has already gone.
func TestTheWaitRunningOutAfterTowerTookItChangesNothing(t *testing.T) {
	h := atTheHoldShort(t)

	_, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)

	late, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	assert.Nil(t, late.Transmission)
}

// A pilot who has already left this frequency cannot be sent anywhere on it.
func TestAnAircraftOffTheFrequencyIsNotSentByTheTimer(t *testing.T) {
	h := atTheHoldShort(t)
	h.Tune(contract.FrequencyHz(120000000))

	result, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.False(t, groundState(t, h).HandedToTower)
}

// A handoff completed at the end of one flight must not carry over to the next
// flight session in the same airframe, or its handoff would be dropped as
// already done.
func TestASecondFlightInTheSameAirframeIsStillHandedOff(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}})

	// The first journey, all the way through the handoff.
	taxiToHold14(t, h)
	require.Contains(t, takenByTower(t, h).Text, "contact Tower")
	require.True(t, groundState(t, h).HandedToTower)

	// The pilot ends the flight and starts another one.
	_, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "")
	require.NoError(t, err)

	after := groundState(t, h)
	assert.False(t, after.HandedToTower, "the last journey's handoff is not this one's")
	assert.Empty(t, after.OfferedToTower)
	assert.Nil(t, after.Taxi, "nor is the last journey's taxi instruction")
	assert.False(t, after.ContactEstablished, "nor having already said hello")

	// The second journey. It gets a handoff of its own.
	offered := taxiToHold14(t, h)
	require.Nil(t, offered.Transmission, "still nothing until Tower agrees")
	require.Equal(t, "14", groundState(t, h).OfferedToTower)

	assert.Contains(t, takenByTower(t, h).Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}
