package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	climbToEight = judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}}
	readingBack  = judgementStub{Intent: "readback", Confidence: 0.95}
)

// A pilot reading back again what they already read back is asking whether
// it was heard. Out of Ottawa on 20 November AC42's readback of the check-in's
// heading was accepted in silence; they read the whole of it back, were told
// "say again", read it back again, and were told "say again" again. The
// repeat is checked against what was last said, and answered.
func TestARepeatedReadbackIsAnsweredReadbackCorrect(t *testing.T) {
	h := identified(t, climbToEight, readingBack, readingBack, readingBack)
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)

	first, err := h.Pilot(context.Background(), "climb and maintain eight thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, first.Transmission, "a correct readback is answered with silence")

	for range 2 {
		again, err := h.Pilot(context.Background(), "climb and maintain eight thousand, test one two three")
		require.NoError(t, err)
		require.NotNil(t, again.Transmission)
		assert.Equal(t, "TEST123, readback correct.", again.Transmission.Text)
		assert.False(t, again.Transmission.RequiresReadback)
	}
	assert.True(t, departureState(t, h).Climb.ReadBack)
}

// A repeat that gets the instruction wrong is corrected, as the first
// readback would have been, and the correction wants a readback of its own.
func TestAWrongRepeatedReadbackIsCorrected(t *testing.T) {
	model := &speaking{turns: []judgementStub{{
		Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"},
	}, climbToEight, readingBack, readingBack, readingBack}}
	h := ottawa(t, model)
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	_, err = h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)

	first, err := h.Pilot(context.Background(), "climb and maintain eight thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, first.Transmission)

	model.readback = readBackWrongly("altitude", "8000", "9000")
	wrong, err := h.Pilot(context.Background(), "climb and maintain nine thousand, test one two three")
	require.NoError(t, err)
	require.NotNil(t, wrong.Transmission)
	assert.Equal(t, "TEST123, negative. climb and maintain eight thousand.", wrong.Transmission.Text)
	assert.True(t, wrong.Transmission.RequiresReadback)
	assert.False(t, departureState(t, h).Climb.ReadBack, "the correction is waiting for its readback")

	model.readback = readbackVerdict{}
	corrected, err := h.Pilot(context.Background(), "climb and maintain eight thousand, test one two three")
	require.NoError(t, err)
	assert.Nil(t, corrected.Transmission, "the correction read back right is answered with silence")
	assert.True(t, departureState(t, h).Climb.ReadBack)
}
