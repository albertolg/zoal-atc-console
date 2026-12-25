package ground_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a field that publishes no Delivery, Delivery shares Ground's channel and
// the two are one controller. A taxi request Delivery hears there is carried to
// Ground and answered as an ordinary call.
func TestGroundAnswersATaxiRequestDeliveryHeardOnThisChannel(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"origin": "gate 12"}},
	}}
	h := complexGround(t, model)
	h.World(at("offfield"))

	payload, err := json.Marshal(map[string]any{
		"text": "Ground, Test one two three, Gate twelve, ready to taxi", "confidence": 0.95, "ordinal": 1,
	})
	require.NoError(t, err)
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "delivery.call_for_ground", From: contract.RoleDelivery, To: contract.RoleGround,
		Payload: payload,
	})
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "Ground answers the call it was given")
	assert.Equal(t, "TEST123, say destination.", result.Transmission.Text)
	require.NotNil(t, groundState(t, h).TaxiConversation)
}
