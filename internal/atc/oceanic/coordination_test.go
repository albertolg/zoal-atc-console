package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A centre handing an aircraft over at the coast, and what became of something
// this position said. Both arrive as records rather than as calls.

// An aircraft is this position's because it is in this area, and a message
// saying one is coming does not put it there.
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

// What became of a transmission matters more here than anywhere else: with no
// radar, a level the pilot never heard is a level nobody would notice them not
// flying. But only the transmission this position is waiting on.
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

// A delivery result with no level outstanding is still recorded: the console
// learns what became of it, and this position has nothing to do about it.
func TestADeliveryResultWithNothingOutstandingIsOnlyRecorded(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))
	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: "tx-1", Delivered: false, Reason: "aircraft_not_addressable",
	})
	require.NoError(t, err)
	assert.Equal(t, "oceanic_delivery_result_recorded", result.NoActionReason)
	assert.Nil(t, oceanicState(t, h).Assigned)
}
