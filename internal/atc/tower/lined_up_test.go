package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// startingTakeoff is a departure just past the 25 threshold, moving down the
// runway at the speed it was doing a moment after brakes release.
func startingTakeoff(view contract.WorldView, meters, knots float64) contract.WorldView {
	from, to := places["threshold25"], places["threshold07"]
	east := (to[1] - from[1]) * 111320 * math.Cos(from[0]*math.Pi/180)
	north := (to[0] - from[0]) * 111320
	length := math.Hypot(east, north)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "ahead", Callsign: "PD2466", AircraftType: "DH8D", Class: contract.TrackParticipant,
		OnGround: true, LatitudeDeg: from[0] + north/length*meters/111320,
		LongitudeDeg:   from[1] + east/length*meters/(111320*math.Cos(from[0]*math.Pi/180)),
		GroundspeedKts: knots, Motion: contract.MotionMoving,
		GroundTrackDeg: bearing("threshold25", "threshold07"),
	})
	return view
}

// Out of Montreal AC21 called ready behind a DH8D starting its takeoff on 24L
// and heard "hold short, traffic on the runway" and, three seconds later,
// "line up and wait". A departure starting its roll from this end is the one
// this aircraft lines up behind, before it is fast enough to call rolling.
func TestADepartureStartingItsTakeoffIsLinedUpBehind(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(startingTakeoff(at("holdshort25", true), 60, 8))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
}

// The same aircraft going the other way, toward this end, is not a departure
// ahead of this one, and the runway is still occupied.
func TestTrafficComingTowardThisEndIsStillTrafficOnTheRunway(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := startingTakeoff(at("holdshort25", true), 60, 8)
	view.Tracks[len(view.Tracks)-1].GroundTrackDeg = bearing("threshold07", "threshold25")
	h.World(view)

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic on the runway")
}

// Into Ottawa an A330 that had landed on 25 was turning off two kilometres down
// the runway when AC21 called ready at the 25 hold line, and Tower said "hold
// short, traffic on the runway" and then, four milliseconds later, "cleared for
// takeoff". Traffic that has landed and is clearing downfield is what line up
// and wait is for (FAA JO 7110.65 3-9-4) (T26).
func TestAnArrivalTurningOffDownfieldIsLinedUpBehind(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := startingTakeoff(at("holdshort25", true), 1500, 7)
	exiting := &view.Tracks[len(view.Tracks)-1]
	exiting.Callsign, exiting.AircraftType = "AC889", "A333"
	exiting.GroundTrackDeg = math.Mod(bearing("threshold25", "threshold07")+60, 360)
	h.World(view)

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
}

// Downfield and stopped is not clearing, and downfield coming back toward this
// end is not either: both are still traffic on the runway.
func TestTrafficDownfieldNotLeavingIsStillTrafficOnTheRunway(t *testing.T) {
	for name, adjust := range map[string]func(*contract.Track){
		"stopped":     func(track *contract.Track) { track.Motion, track.GroundspeedKts = contract.MotionStopped, 0 },
		"coming back": func(track *contract.Track) { track.GroundTrackDeg = bearing("threshold07", "threshold25") },
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
			view := startingTakeoff(at("holdshort25", true), 1500, 7)
			adjust(&view.Tracks[len(view.Tracks)-1])
			h.World(view)

			result, err := h.Pilot(context.Background(), "ready for departure")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "traffic on the runway")
		})
	}
}
