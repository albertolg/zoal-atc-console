package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A direct a pilot asks for is looked at for traffic as the turn back from a vector
// is.
func TestADirectIntoTrafficIsNotGiven(t *testing.T) {
	h := directing(t, judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": "eastb"}})
	view := flying(-74, 35000, 90)
	view.Tracks = []contract.Track{traffic()}

	result, err := h.World(view).Pilot(context.Background(), "request direct eastb")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable direct EASTB due traffic.", result.Transmission.Text)
	assert.Empty(t, centerState(t, h).Direct)
}

// Back onto an arrival is a turn as well, and down through what is under it.
func TestAnArrivalIsNotRejoinedThroughTraffic(t *testing.T) {
	h := descendingViaAsking(t,
		judgementStub{Intent: "weather_deviation", Confidence: 0.92},
		judgementStub{Intent: "direct_request", Confidence: 0.93, Slots: map[string]string{"fix": "VITEV"}},
	)
	_, err := h.Pilot(context.Background(), "request deviation for weather")
	require.NoError(t, err)
	view := eastOfBooth(30, 440)
	own := view.Ownship
	from := own.Position()
	at := from.Ahead(own.HeadingDeg, 8, time.Hour)
	view.Tracks = []contract.Track{{ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "B772",
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: own.AltitudeFtMSL - 1500,
		GroundTrackDeg: own.HeadingDeg - 180, GroundspeedKts: 400, Motion: contract.MotionMoving}}

	heard, err := h.World(view).Pilot(context.Background(), "clear of weather, request direct VITEV")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Equal(t, "TEST123, unable direct VITEV due traffic.", heard.Transmission.Text)
	assert.False(t, centerState(t, h).DescendVia)
}
