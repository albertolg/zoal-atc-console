package approach_test

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// converging is a DH8D four miles ahead on a reciprocal at the aircraft's own
// altitude.
func converging(view contract.WorldView) contract.WorldView {
	own := view.Ownship
	radians := own.HeadingDeg * math.Pi / 180
	meters := 4.0 * 1852
	view.Tracks = []contract.Track{{
		ID: "converging", Class: contract.TrackParticipant, AircraftType: "DH8D",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(radians)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: own.AltitudeFtMSL, GroundTrackDeg: math.Mod(own.HeadingDeg+180, 360), GroundspeedKts: 200,
		Motion: contract.MotionMoving,
	}}
	return view
}

// There is one alert per encounter, not one per aircraft for the whole flight:
// once the encounter is over, the same aircraft converging again is alerted on
// again.
func TestASecondEncounterWithTheSameAircraftIsAlertedAgain(t *testing.T) {
	h := arriving(t)
	first, err := h.Advance(time.Minute).World(converging(out(15, 45, 8000))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "traffic alert")

	_, err = h.Advance(time.Minute).World(out(14, 45, 8000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, approachState(t, h).AlertedTracks, "the encounter is over")

	again, err := h.Advance(time.Minute).World(converging(out(12, 45, 8000))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "traffic alert")
}
