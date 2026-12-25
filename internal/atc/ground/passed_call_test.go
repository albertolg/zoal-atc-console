package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// passed delivers a pilot's call that another position on this channel heard
// and passed to Ground.
func passed(t *testing.T, h *scenario.Harness, from contract.Role, words string, ordinal uint64) atcruntime.Result {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"text": words, "confidence": 0.95, "ordinal": ordinal})
	require.NoError(t, err)
	result, err := h.Captured(ordinal).Coordination(context.Background(), contract.CoordinationEvent{
		Kind: string(from) + ".call_for_ground", From: from, To: contract.RoleGround, Payload: payload,
	})
	require.NoError(t, err)
	return result
}

// Where several positions share one channel, a call for Ground may be heard by
// another. Ground answers it as an ordinary call whichever position heard it.
func TestGroundAnswersACallTowerOrApproachHeardOnThisChannel(t *testing.T) {
	for _, from := range []contract.Role{contract.RoleTower, contract.RoleApproach} {
		t.Run(string(from), func(t *testing.T) {
			h := complexGround(t, &speaking{turns: []judgementStub{
				{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
			}})
			h.World(at("gate12"))
			result := passed(t, h, from, "test one two three, taxi runway one four", 9)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "taxi")
			assert.NotNil(t, groundState(t, h).Taxi)
		})
	}
}

// Only the position named in the event kind may pass a call.
func TestACallFromASeatThatDidNotHearItIsNotAnswered(t *testing.T) {
	h := complexGround(t, &speaking{})
	h.World(at("gate12"))
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "tower.call_for_ground", From: contract.RoleCenter, To: contract.RoleGround,
		Payload: json.RawMessage(`{"text":"request taxi"}`),
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
}

// A pilot reading back "remain this frequency" is answering the other position.
// Ground has nothing outstanding and says nothing, and a request behind it is
// answered.
func TestAReadbackOfTheOtherSeatIsNotDoubtedHere(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{{Intent: "readback", Confidence: 0.9}}})
	h.World(at("gate12"))
	result := passed(t, h, contract.RoleTower, "remaining this frequency, test one two three", 4)
	assert.Nil(t, result.Transmission)

	h = complexGround(t, saying(
		judgementStub{Intent: "readback", Confidence: 0.9},
		judgementStub{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
	))
	h.World(at("gate12"))
	result = passed(t, h, contract.RoleTower, "remaining this frequency, taxi runway one four, test one two three", 4)
	require.NotNil(t, result.Transmission)
	assert.NotNil(t, groundState(t, h).Taxi)
}

// The runtime counts a passed call as coordination, so the reminder is marked
// with this aircraft's older turn. It must still go out when fired with that
// mark.
func TestTheReadbackReminderForAPassedCallIsNotHeldOffForever(t *testing.T) {
	h := complexGround(t, &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
	}})
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "ground, test one two three")
	require.NoError(t, err)

	result := passed(t, h, contract.RoleTower, "test one two three, taxi runway one four", 9)
	require.NotNil(t, result.Transmission)
	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: result.Transmission.ID, Delivered: true})
	require.NoError(t, err)

	var reminder contract.TimerChange
	for _, timer := range result.Timers {
		if timer.Kind == "ground.readback_overdue" {
			reminder = timer
		}
	}
	require.NotEmpty(t, reminder.ID)
	require.Less(t, reminder.ArmedAtTurn, uint64(9), "the runtime's own count, which is why Ground keeps the turn")

	fired, err := h.Execute(context.Background(), contract.Input{
		EventID: "reminder-1", Kind: contract.InputTimerFired, OccurredAt: reminder.Deadline,
		Flight: contract.FlightView{
			ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: groundChannel, TurnsCaptured: 9,
		},
		Station: contract.StationView{
			ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel,
		},
		World: at("gate12"),
		Timer: &contract.TimerEvent{ID: reminder.ID, Kind: reminder.Kind, ArmedAtTurn: reminder.ArmedAtTurn},
	})
	require.NoError(t, err)
	require.NotNil(t, fired.Transmission, fired.NoActionReason)
	assert.Contains(t, fired.Transmission.Text, "verify")
}
