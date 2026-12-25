package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// trafficAt puts an aircraft some miles from the aircraft on a bearing,
// flying a track at an altitude.
func trafficAt(view contract.WorldView, bearingDeg, miles, altitudeFt, trackDeg float64) contract.WorldView {
	own := view.Ownship
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	view.Tracks = []contract.Track{{
		ID: "participant:ai:ACA976", FlightID: "ai:ACA976", Callsign: "ACA976",
		Class: contract.TrackParticipant, AircraftType: "B738",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(radians)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: trackDeg, GroundspeedKts: 210,
		Motion: contract.MotionMoving,
	}}
	return view
}

// After an alert, an owed level with traffic at it waits, and the part of the
// descent that is separated from the traffic is given meanwhile.
func TestAfterAnAlertTheSeparatedPartOfTheDescentIsGiven(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
		{Intent: "readback", Confidence: 0.95},
	}}
	h := vectoring(t, model, relativeTo(-10, 4, 250, 8000))
	_, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.Equal(t, 3000, approachState(t, h).Assigned.AltitudeFt)

	// Coming down from six thousand toward three, with the B738 converging head
	// on at five.
	descending := relativeTo(-10, 4, 250, 6000)
	alert, err := h.World(trafficAt(descending, 250, 5, 5000, 70)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	require.Contains(t, alert.Transmission.Text, "traffic alert")
	climbedTo := approachState(t, h).Assigned.AltitudeFt
	require.GreaterOrEqual(t, climbedTo, 6000)
	require.Equal(t, 3000, approachState(t, h).WantedFt)
	_, err = h.Pilot(context.Background(), "maintain six thousand, test one two three")
	require.NoError(t, err)
	require.True(t, approachState(t, h).Assigned.ReadBack)

	// Level at the alert's altitude, the B738 underneath on nearly the same
	// track at the owed level.
	level := relativeTo(-10, 4, 250, float64(climbedTo))
	held, err := h.World(trafficAt(level, 120, 0.4, 3100, 240)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission, "not silence: %s %+v %+v", held.NoActionReason, approachState(t, h).Assigned, approachState(t, h).AlertedTracks)
	assert.Contains(t, held.Transmission.Text, "descend and maintain")
	assert.Contains(t, held.Transmission.Text, "expect lower")
	assigned := approachState(t, h).Assigned.AltitudeFt
	assert.Less(t, assigned, climbedTo)
	assert.GreaterOrEqual(t, assigned, 3600,
		"five hundred feet over traffic whose route nobody here controls (7-9-4, A62)")
}

// A part-way level the aircraft is all but at is not given, because it would be
// through it before it is said. The descent is owed, and given when the traffic
// is clear.
func TestAPartWayLevelTheAircraftIsAlmostAtIsNotGiven(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "approach_request", Confidence: 0.95, Slots: map[string]string{"approach": "ils", "runway": "08R"}},
	}}
	start := relativeTo(-10, 4, 250, 4300)
	h := vectoring(t, model, trafficAt(start, 120, 0.4, 2800, 240))

	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "four thousand")
}
