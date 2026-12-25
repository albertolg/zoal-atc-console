package approach_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func saying(more ...judgementStub) *speaking {
	model := requestingTheILS()
	model.turns = append(model.turns, more...)
	return model
}

// missesTheILS clears an arrival for the ILS and has it go missed, and is what
// the pilot is told.
func missesTheILS(t *testing.T, h *scenario.Harness) string {
	t.Helper()
	_, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, approachState(t, h).Approach)

	missed, err := h.Advance(flown).World(relativeTo(-1, 0, trueCourse08R, 1500)).
		Pilot(context.Background(), "missed approach")
	require.NoError(t, err)
	require.NotNil(t, missed.Transmission)
	return missed.Transmission.Text
}

// A pilot who goes missed is vectored for the approach again, not answered with
// the clearance just missed.
func TestAMissedApproachIsSequencedAgain(t *testing.T) {
	h := vectoring(t, saying(judgementStub{Intent: "missed_approach", Confidence: 0.95}), relativeTo(17, -3, 99, 4000))
	text := missesTheILS(t, h)
	assert.Contains(t, text, "TEST123, roger, ")
	assert.Contains(t, text, "climb and maintain three thousand")
	assert.Contains(t, text, "vectors ILS runway zero eight right approach")
	assert.NotContains(t, text, "cleared")
	state := approachState(t, h)
	assert.Nil(t, state.Approach, "the approach missed is over")
	require.NotNil(t, state.Vectoring)
}

// The tower gives back an arrival that went around. Its check-in here is the
// missed approach.
func TestAnArrivalTheTowerGivesBackIsSequencedOnItsCall(t *testing.T) {
	h := vectoring(t, saying(judgementStub{Intent: "check_in", Confidence: 0.95}), relativeTo(17, -3, 99, 4000))
	_, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)

	payload, _ := json.Marshal(map[string]string{"runway": "08R", "callsign": "TEST123", "purpose": "missed_approach"})
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleApproach, Payload: payload,
	})
	require.NoError(t, err)
	assert.True(t, approachState(t, h).MissedPending)

	back, err := h.Advance(flown).World(relativeTo(-2, 0, trueCourse08R, 2000)).
		Pilot(context.Background(), "approach, test one two three, missed approach, with you")
	require.NoError(t, err)
	require.NotNil(t, back.Transmission)
	assert.Contains(t, back.Transmission.Text, "vectors ILS runway zero eight right approach")
	assert.False(t, approachState(t, h).MissedPending)
}

// A mayday with nothing more is asked for the nature of the emergency and the
// pilot's intentions (10-2-1).
func TestAMaydayIsAnsweredWithWhatIsNeededToHelp(t *testing.T) {
	h := vectoring(t, &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "distress", Confidence: 0.95},
		{Intent: "unknown", Confidence: 0.9},
	}}, relativeTo(-10, 4, 250, 8000))

	result, err := h.Pilot(context.Background(), "mayday mayday, test one two three, emergency")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say nature of emergency and intentions.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	require.NotNil(t, approachState(t, h).Emergency)

	later, err := h.Pilot(context.Background(), "we need to get down soon")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.NotContains(t, later.Transmission.Text, "stand by")
	assert.Equal(t, "TEST123, roger, say intentions.", later.Transmission.Text)
}

// The runway asked for in the mayday is given against the flow and with
// traffic on the field, because an aircraft in distress has priority (2-1-4).
func TestAMaydayGetsTheRunwayItAsksFor(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "distress", Confidence: 0.97, Slots: map[string]string{"problem": "engine failure", "runway": "26L"}},
	}}
	h := vectoringWith(t, model, withLeader(relativeTo(-10, 4, 250, 8000), 6), nil, nil, ils08R, ils26L)

	result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, request runway two six left")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	text := result.Transmission.Text
	assert.Contains(t, text, "TEST123, roger mayday, ")
	assert.NotContains(t, text, "unable")
	assert.Contains(t, text, "runway two six left")
	require.NotNil(t, approachState(t, h).Vectoring)
	assert.Equal(t, "26L", approachState(t, h).Vectoring.Runway)
}

// Squawking 7700 is an emergency this position can see, and it asks once
// (10-2-5e).
func TestAnEmergencySquawkIsAskedAboutOnce(t *testing.T) {
	h := vectoring(t, saying(), relativeTo(-20, 4, 250, 8000))
	world := relativeTo(-20, 4, 250, 8000)
	world.Ownship.SquawkCode = 7700

	first, err := h.World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	assert.Equal(t, "TEST123, I show you squawking emergency, say nature of emergency and intentions.", first.Transmission.Text)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "squawking emergency")
	}
}

// Handed to Tower, sent around and given back, the aircraft is this position's
// again, and Tower's channel is not offered until the arrival is handed over
// again. A pilot who took it early would reach a Tower with nothing to land
// them with.
func TestAnArrivalGivenBackIsNotOfferedTheTowerItLeft(t *testing.T) {
	ctx := context.Background()
	model := requestingTheILS()
	model.turns = append(model.turns,
		judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}})
	h := vectoring(t, model, relativeTo(17, -3, 99, 3000))
	_, err := h.Pilot(ctx, "request the ILS runway zero eight right")
	require.NoError(t, err)
	_, err = h.Pilot(ctx, "three thousand until established, cleared ILS zero eight right, test one two three")
	require.NoError(t, err)
	handed, err := h.Advance(flown).World(relativeTo(8, 0.2, 99, 3000)).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Tower")
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	require.Equal(t, towerChannel, menu.NextFrequencyHz)

	payload, _ := json.Marshal(map[string]string{"runway": "08R", "callsign": "TEST123", "purpose": "missed_approach"})
	_, err = h.Coordination(ctx, contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleApproach, Payload: payload,
	})
	require.NoError(t, err)
	require.True(t, approachState(t, h).MissedPending)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Zero(t, menu.NextFrequencyHz, "nobody has handed the arrival to Tower again")
}

// Handed back by the tower after a go-around, an arrival already identified is
// offered no check-in. The missed approach is the call expected instead, and
// pressing it sequences the aircraft again.
func TestTheMissedApproachIsTheCallExpectedAfterTheTowerGivesItBack(t *testing.T) {
	ctx := context.Background()
	h := vectoring(t, saying(), relativeTo(17, -3, 99, 4000))
	_, err := h.Pilot(ctx, "request the ILS runway zero eight right")
	require.NoError(t, err)
	payload, _ := json.Marshal(map[string]string{"runway": "08R", "callsign": "TEST123", "purpose": "missed_approach"})
	_, err = h.Coordination(ctx, contract.CoordinationEvent{
		Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleApproach, Payload: payload,
	})
	require.NoError(t, err)

	h.Advance(flown).World(relativeTo(-2, 0, trueCourse08R, 2000))
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	expected := ""
	for _, item := range menu.Items {
		if item.Expected {
			expected = item.Key
		}
	}
	require.Equal(t, "missed_approach", expected)

	back, err := h.Press(ctx, "missed_approach")
	require.NoError(t, err)
	require.NotNil(t, back.Transmission)
	assert.Contains(t, back.Transmission.Text, "vectors ILS runway zero eight right approach")
	assert.False(t, approachState(t, h).MissedPending)
}

// A pilot who called the missed approach and never got the answer is worked
// again. The heading stood on record as given, so nothing more was said, and an
// airliner flew level away from Los Angeles until the run ended.
func TestAnAnswerThePilotNeverGotIsGivenAgain(t *testing.T) {
	h := vectoring(t, saying(judgementStub{Intent: "missed_approach", Confidence: 0.95}), relativeTo(17, -3, 99, 4000))
	_, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	missed, err := h.Advance(flown).World(relativeTo(-1, 0, trueCourse08R, 1500)).
		Pilot(context.Background(), "missed approach")
	require.NoError(t, err)
	require.NotNil(t, missed.Transmission)
	require.NotNil(t, approachState(t, h).Vectoring)

	_, err = h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: missed.Transmission.ID, Reason: "aircraft_not_listening_on_frequency",
	})
	require.NoError(t, err)
	state := approachState(t, h)
	if state.Assigned != nil {
		assert.NotEqual(t, missed.Transmission.ID, state.Assigned.ID, "never heard, so never assigned")
	}

	again, err := h.Advance(flown).World(relativeTo(-4, 0, trueCourse08R, 2500)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission, "%s", again.NoActionReason)
	assert.Contains(t, again.Transmission.Text, "vector")
}
