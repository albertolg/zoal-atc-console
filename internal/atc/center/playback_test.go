package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The readback window opens when the transmission has played in the cockpit,
// not when the level is decided. The time in between can use up most of the
// window.
func TestTheReadbackClockStartsWhenTheClimbHasPlayed(t *testing.T) {
	h := separating(t, newLevelBook(), requesting("36000"))
	h.World(westbound(35000))
	_, err := h.Pilot(context.Background(), "miami center, test one two three, flight level three five zero")
	require.NoError(t, err)
	issued, err := h.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	climb := centerState(t, h).Assigned
	require.NotNil(t, climb)

	played, err := h.Advance(16*time.Second).Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: climb.ID, Delivered: true,
	})
	require.NoError(t, err)
	require.Len(t, played.Timers, 1, "the readback clock restarts on playback")
	assert.Equal(t, climb.ID+":readback", played.Timers[0].ID)
	assert.False(t, played.Timers[0].Cancel)
}
