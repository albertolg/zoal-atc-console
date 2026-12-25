package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// extendedTwice is an arrival that has been sent out to lose height twice and
// is still too high, pointed at final thirteen miles out.
func extendedTwice(t *testing.T, traffic ...contract.Track) (*scenario.Harness, contract.WorldView) {
	t.Helper()
	h := vectoring(t, requestingTheILS(), relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	high := relativeTo(15, 3, trueCourse08R+90, 7500)
	high.Tracks = traffic
	for extension := 1; extension <= 2; extension++ {
		result, err := h.Advance(flown).World(high).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission, "extension %d", extension)
	}
	require.Equal(t, uint8(2), approachState(t, h).Vectoring.Extensions)
	return h, high
}

// Extended twice and still too high, it is given a three-sixty where it is when
// nobody else is there, and left to fly it.
func TestAnArrivalStillTooHighIsGivenAThreeSixty(t *testing.T) {
	h, high := extendedTwice(t)

	orbit, err := h.Advance(flown).World(high).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, orbit.Transmission)
	assert.Regexp(t, `^TEST123, make (left|right) three-sixty\.$`, orbit.Transmission.Text)
	require.Len(t, orbit.Transmission.Elements, 1, "a pilot who flies by the elements turns too")
	assert.Equal(t, contract.ElementThreeSixty, orbit.Transmission.Elements[0].Kind)
	assert.Contains(t, orbit.Transmission.Text, "make "+string(orbit.Transmission.Elements[0].Turn)+" ")
	assert.True(t, approachState(t, h).Vectoring.Orbited)
	assert.Nil(t, approachState(t, h).Approach)

	turning := high
	turning.Ownship.HeadingDeg = trueCourse08R - 90
	quiet, err := h.Advance(time.Minute).World(turning).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, quiet.Transmission, "half way round is not somewhere to be given anything")
}

// With traffic where the circle would be flown, there is no three-sixty, and
// the arrival is turned in.
func TestNoThreeSixtyWithTrafficThere(t *testing.T) {
	// Four miles out and twelve hundred feet above: separated, and inside
	// the room a circle needs.
	near := relativeTo(17, 3, trueCourse08R+180, 8700).Ownship
	h, high := extendedTwice(t, contract.Track{
		ID: "above", Class: contract.TrackParticipant, AircraftType: "B738",
		LatitudeDeg: near.LatitudeDeg, LongitudeDeg: near.LongitudeDeg, AltitudeFtMSL: 8700,
		GroundTrackDeg: trueCourse08R + 180, GroundspeedKts: 210, Motion: contract.MotionMoving,
	})

	result, err := h.Advance(flown).World(high).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "three-sixty")
	}
	assert.False(t, approachState(t, h).Vectoring != nil && approachState(t, h).Vectoring.Orbited)
}
