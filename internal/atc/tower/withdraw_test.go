package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A crossing the pilot never heard is withdrawn, and the runway held for it
// goes back.

// clearedAcross is Tower holding the pavement for a crossing it has issued.
func clearedAcross(t *testing.T) (*scenario.Harness, *authority, string) {
	t.Helper()
	h, runways := ottawa(t, judging("contact", 0.95, nil))
	h.World(at("holdshort07", true))

	_, err := h.Coordination(context.Background(), lentToCross("07", "25"))
	require.NoError(t, err)
	said := checksIn(t, h)
	require.NotNil(t, said.Transmission, "the crossing went out")
	require.NotEmpty(t, towerState(t, h).HoldsPavement, "so the runway is held for it")
	return h, runways, said.Transmission.ID
}

func TestACrossingTheAircraftNeverHeardGivesThePavementBackAtOnce(t *testing.T) {
	h, runways, id := clearedAcross(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: false, Reason: "socket_closed",
	})
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_not_delivered", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the pavement comes back now, not when the hold expires")
}

func TestADeliveredCrossingKeepsThePavement(t *testing.T) {
	h, runways, id := clearedAcross(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_delivered", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held, "the aircraft is crossing on it")
}

// Nothing is said. The pilot did not hear the crossing, so they are still
// holding short.
func TestAWithdrawnCrossingSaysNothingToThePilot(t *testing.T) {
	h, _, id := clearedAcross(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: false, Reason: "socket_closed",
	})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
}

// The aircraft is still here to cross. This position must not believe it has
// already said the words, or the pilot would never be cleared across.
func TestAWithdrawnCrossingCanBeIssuedAgain(t *testing.T) {
	h, runways, id := clearedAcross(t)
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: id, Delivered: false, Reason: "socket_closed",
	})
	require.NoError(t, err)

	again := checksIn(t, h)
	require.NotNil(t, again.Transmission, "asking again gets the crossing")
	assert.Contains(t, again.Transmission.Text, "cross runway")
	assert.NotEqual(t, id, again.Transmission.ID, "and it is a new transmission")
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held, "with the pavement taken again")
}

// A delivery result about something else leaves the crossing alone.
func TestADeliveryResultForAnotherTransmissionLeavesTheCrossingStanding(t *testing.T) {
	h, runways, _ := clearedAcross(t)

	result, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: "some-other-transmission", Delivered: false, Reason: "socket_closed",
	})
	require.NoError(t, err)
	assert.Equal(t, "tower_delivery_result_recorded", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}
