package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival the pilot never heard is given again. On record as descending via
// it, an airliner was handed to Approach for Los Angeles still level at 31,000
// feet.
func TestAnArrivalNobodyHeardIsGivenAgain(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}}}
	h := intoVancouverHearing(t, model, "08R", "DCT BEVEL DCT 4930N11500W DCT BOOTH CANUC7", vancouver, eastOfBooth(66, 440))
	cleared := observed(t, h, eastOfBooth(66, 440))
	require.NotNil(t, cleared)
	require.Contains(t, cleared.Text, "descend via the CANUC seven arrival")

	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: cleared.ID, Reason: "aircraft_not_listening_on_frequency",
	})
	require.NoError(t, err)
	assert.False(t, centerState(t, h).DescendVia)

	h.Advance(10 * time.Second)
	again := observed(t, h, eastOfBooth(65, 440))
	require.NotNil(t, again)
	assert.Equal(t, cleared.Text, again.Text)
	require.NoError(t, h.Played(context.Background()))

	h.Advance(10 * time.Second)
	assert.Nil(t, observed(t, h, eastOfBooth(64, 440)), "heard, and given once")
	assert.True(t, centerState(t, h).DescendVia)
}
