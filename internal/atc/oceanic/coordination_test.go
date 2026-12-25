package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A centre's handoff at the coast and the delivery results of this position's
// own transmissions. Both arrive as records rather than as calls.

// An aircraft becomes this position's by being in this area, not by a message
// saying it is coming.
func TestACoordinationSayingAnAircraftIsComingDoesNotMoveIt(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))

	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleOceanic,
		Payload: []byte(`{"callsign":"TEST123","altitudeFt":35000}`),
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "a handoff is not a call and is not answered as one")

	held := oceanicState(t, h)
	assert.Equal(t, "center.handoff", held.LastCoordination, "and it is recorded")
	assert.Empty(t, held.HandedTo, "the aircraft is not this position's to give away on somebody's say-so")
}

// Only the result of the transmission this position is waiting on changes the
// assigned level.
func TestADeliveryResultAboutAnotherTransmissionChangesNothing(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	issued := oceanicState(t, h).Assigned
	require.NotNil(t, issued)

	another, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: "some-other-transmission", Delivered: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "oceanic_delivery_result_recorded", another.NoActionReason)
	assert.Empty(t, another.Timers, "and it does not open a window on a level it is not about")

	held := oceanicState(t, h)
	require.NotNil(t, held.Assigned)
	assert.Equal(t, issued.ID, held.Assigned.ID)
	assert.False(t, held.Assigned.Heard, "the level is still owed its readback")
}

// A delivery result with no level outstanding is only recorded.
func TestADeliveryResultWithNothingOutstandingIsOnlyRecorded(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))
	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: "tx-1", Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "oceanic_delivery_result_recorded", result.NoActionReason)
	assert.Nil(t, oceanicState(t, h).Assigned)
}
