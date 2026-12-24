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

// G23. A transfer of communications belongs after the receiving controller has
// the aircraft (FAA JO 7110.65 2-1-14). Ground used to tell the pilot to change
// frequency and find out afterwards whether anybody had agreed to work them.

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

// A facility hosting no Tower at all would otherwise park every departure at
// the hold short with nothing said. The wait is short and running out of it
// sends the aircraft.
func TestNobodyAnsweringStillSendsTheAircraft(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// Tower refusing is the case the old behaviour could not express at all: the
// aircraft had already been sent. It stays at the hold short, which is where
// Ground put it and the only place it is safe, and the pilot is told nothing
// because they were never told they were going anywhere.
func TestTowerRefusingLeavesTheAircraftWhereItIs(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_refused", "14"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)

	state := groundState(t, h)
	assert.False(t, state.HandedToTower)
	assert.Empty(t, state.OfferedToTower, "the offer is over, and was not taken")
}

// An answer about a runway this aircraft was never offered for is an answer to
// somebody else's handoff.
func TestAnAnswerAboutAnotherRunwayMovesNobody(t *testing.T) {
	h := atTheHoldShort(t)

	result, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "25"))
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.False(t, groundState(t, h).HandedToTower)
}

// Accepted twice is sent once. The coordination carrier delivers at least once,
// and a pilot told to contact Tower twice is a controller repeating itself over
// a frequency somebody else is using.
func TestAcceptingTwiceSendsTheAircraftOnce(t *testing.T) {
	h := atTheHoldShort(t)

	first, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	again, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
}

// The timer cannot send an aircraft that has already gone.
func TestTheWaitRunningOutAfterTowerTookItChangesNothing(t *testing.T) {
	h := atTheHoldShort(t)

	_, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)

	late, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	assert.Nil(t, late.Transmission)
}

// A pilot who has retuned before anybody answered is not on this frequency to
// be sent anywhere.
func TestAnAircraftOffTheFrequencyIsNotSentByTheTimer(t *testing.T) {
	h := atTheHoldShort(t)
	h.Tune(contract.FrequencyHz(120000000))

	result, err := h.TimerID(context.Background(), "handoff:14", "ground.handoff_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.False(t, groundState(t, h).HandedToTower)
}

// The second journey in one airframe, which is the live failure.
//
// A handoff completed at the end of one flight leaves HandedToTower set. The
// pilot then shut down, started again, taxied out and reported holding short —
// and every acceptance Tower sent was answered "the aircraft has already
// gone", because as far as Ground's own state was concerned it had. The pilot
// reported holding short twice, Tower agreed both times, and nobody ever said
// "contact Tower". They eventually called Tower themselves.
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
