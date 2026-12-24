package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// beside moves the last track sideways off the 25 centreline, to the left of
// the landing direction.
func beside(view contract.WorldView, meters float64) contract.WorldView {
	track := &view.Tracks[len(view.Tracks)-1]
	course := bearing("threshold25", "threshold07") * math.Pi / 180
	left := course - math.Pi/2
	track.LatitudeDeg += meters * math.Cos(left) / 111320
	track.LongitudeDeg += meters * math.Sin(left) / (111320 * math.Cos(track.LatitudeDeg*math.Pi/180))
	return view
}

// Into Hanoi VJ156 was waiting at a crossing 2.2 km down 11R, 54 metres from
// the centreline, and AC21 calling ready at the threshold was told "hold short
// of runway one one right, traffic on the runway" (T39). An aircraft stopped at
// a holding point is where it should be, and not on the runway.
func TestAnAircraftStoppedAtAHoldingPointIsNotOnTheRunway(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := startingTakeoff(at("holdshort25", true), 2200, 0)
	waiting := &view.Tracks[len(view.Tracks)-1]
	waiting.Callsign, waiting.AircraftType = "VJ156", "A321"
	waiting.Motion, waiting.GroundspeedKts = contract.MotionStopped, 0
	h.World(beside(view, 54))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "traffic on the runway")
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}

// The same aircraft moving there may be about to enter, and one stopped on the
// pavement itself is on the runway: both still hold the departure.
func TestAnAircraftOnTheRunwayEdgeOrMovingBesideItStillHoldsTheDeparture(t *testing.T) {
	for name, adjust := range map[string]func(*contract.WorldView){
		"moving beside": func(view *contract.WorldView) {
			track := &view.Tracks[len(view.Tracks)-1]
			track.Motion, track.GroundspeedKts = contract.MotionMoving, 6
			track.GroundTrackDeg = math.Mod(bearing("threshold25", "threshold07")+180, 360)
			*view = beside(*view, 54)
		},
		"stopped on the edge": func(view *contract.WorldView) {
			track := &view.Tracks[len(view.Tracks)-1]
			track.Motion, track.GroundspeedKts = contract.MotionStopped, 0
			*view = beside(*view, 20)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
			view := startingTakeoff(at("holdshort25", true), 2200, 0)
			adjust(&view)
			h.World(view)

			result, err := h.Pilot(context.Background(), "ready for departure")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "traffic on the runway")
		})
	}
}

// A hold short read back word for word was answered "say again", because Tower
// only knew how to check the readback of a clearance (T39).
func TestAHoldShortReadBackIsCheckedAgainstTheHold(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "readback", Confidence: 0.95},
	}}
	h, _ := ottawa(t, model)
	view := startingTakeoff(at("holdshort25", true), 2200, 0)
	view.Tracks[len(view.Tracks)-1].Motion = contract.MotionStopped
	h.World(view)

	held, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold short of runway two five, traffic on the runway")

	readback, err := h.Pilot(context.Background(), "hold short of runway two five, traffic on the runway, test one two three")
	require.NoError(t, err)
	assert.Nil(t, readback.Transmission, "a correct readback is answered with silence")
	assert.Equal(t, "tower_hold_short_read_back", readback.NoActionReason)
}
