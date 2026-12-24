package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The arrival's reminder waits for the cockpit to have played it, and comes
// once it has. Center used to record only a level as played, so with the wait
// in place an arrival nobody read back would never have been asked about.
func TestAnArrivalIsRemindedOnlyOnceItHasPlayed(t *testing.T) {
	h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "TICAT")
	arrival := centerState(t, h).ArrivalClearance
	require.NotNil(t, arrival)
	timer := contract.TimerChange{ID: arrival.ID + ":readback", Kind: "center.readback_overdue"}

	early, err := h.Advance(time.Minute).Fire(context.Background(), timer)
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "nothing is asked of a pilot still hearing the clearance")

	_, err = h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: arrival.ID, Delivered: true})
	require.NoError(t, err)
	require.True(t, centerState(t, h).ArrivalClearance.Heard)

	due, err := h.Advance(time.Minute).Fire(context.Background(), timer)
	require.NoError(t, err)
	require.NotNil(t, due.Transmission, due.NoActionReason)
	assert.Contains(t, due.Transmission.Text, "verify readback")
}
