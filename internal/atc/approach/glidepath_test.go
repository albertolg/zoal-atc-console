package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival that would meet the localizer above the glidepath is sent out to
// come down, not cleared.
func TestAnArrivalAboveTheGlidepathIsNotTurnedOn(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(17.5, -3, trueCourse08R, 8800))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared")
	// The descent came with the identification; the vector does not say it
	// again.
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)
	assert.Nil(t, approachState(t, h).Approach)

	// Out, down, and then in: the base once it can make the glidepath from
	// there, and the clearance once it is pointed at final.
	out, err := h.Advance(flown).World(relativeTo(21, -4, trueCourse08R+180, 4500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, out.Transmission)
	assert.Contains(t, out.Transmission.Text, "heading")
	assert.True(t, approachState(t, h).Vectoring.Base)

	in, err := h.Advance(flown).World(relativeTo(20, -3, trueCourse08R-90, 3500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, in.Transmission)
	assert.Contains(t, in.Transmission.Text, "cleared ILS runway zero eight right approach")
}

// On vectors already, an aircraft that reaches the turn-in point too high is
// extended, not turned in; one at the glidepath is turned in.
func TestATurnInTooHighIsAnExtension(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)

	high, err := h.Advance(flown).World(relativeTo(15, 3, trueCourse08R+90, 7500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, high.Transmission)
	assert.NotContains(t, high.Transmission.Text, "cleared")
	assert.Equal(t, uint8(1), approachState(t, h).Vectoring.Extensions)
}

// At or below the altitude the approach is joined at, an aircraft is never too
// high, wherever it is.
func TestAtTheJoinAltitudeTheTurnOnIsUnchanged(t *testing.T) {
	h := vectoring(t, requestingTheILS(), relativeTo(8, -3, 99, 3000))

	result, err := h.Pilot(context.Background(), "request the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared ILS runway zero eight right approach")
}
