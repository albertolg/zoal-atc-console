package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Miami Center decided "climb and maintain flight level three seven zero"
// at 13:41:36, the model and the voice took until 13:41:52 to put it in the
// cockpit, and "verify readback" went out at 13:41:57 — four seconds after the
// pilot heard it. The readback window opens when the transmission has played.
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
