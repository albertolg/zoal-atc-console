package approach_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Chicago on 28 November ACA252 was vectored for 27R from the north-east,
// "turn left heading one six five", toward the far end of a downwind 22 miles
// out. Two and a half minutes later it was eight miles beside final at 14,000
// feet, still flying that heading, outbound and closing the downwind line at
// 110 degrees to the final course. Within 120 degrees of the course counted as
// converging on final, so it was taken for an aircraft on its base, positioned
// to turn in and too high, and told "make left three-sixty". The frequency was
// busy and the three-sixty aired a minute later, nearly on the centreline; the
// orbit at 310 knots carried it through final (A71).
//
// An aircraft that has not been given its base and is still flying away from
// the field, short of where its downwind turns in, is on its way to the
// downwind, whatever angle it closes the downwind line at.
func TestAnArrivalHeadingForItsDownwindIsNotTakenForOneOnItsBase(t *testing.T) {
	// On the way in from beyond the downwind, closing it at 115 degrees to the
	// final course.
	inbound := func(outboundNM, leftNM float64) contract.WorldView {
		high := flying(relativeTo(outboundNM, leftNM, trueCourse08R+180-65, 14000), "A319", 255)
		high.Ownship.GroundspeedKts = 330
		return high
	}
	model := &speaking{turns: append(requestingTheILS().turns, judgementStub{Intent: "readback", Confidence: 0.95})}
	h := vectoringWith(t, model, inbound(5, 15.9), nil, characteristics(), ils08R)
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "wilco, test one two three")
	require.NoError(t, err)
	require.False(t, approachState(t, h).Vectoring.Base)

	result, err := h.Advance(flown).World(inbound(14, 7.9)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Contains(t, result.Transmission.Text, "turn right heading two three five.",
		"still being taken to its downwind, not orbited")
}
