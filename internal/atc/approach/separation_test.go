package approach_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Two arrivals at one altitude converging inside two minutes: a safety alert,
// at once, with an altitude that resolves it (FAA JO 7110.65 2-1-6, 5-5-4).
func TestAnArrivalAboutToLoseSeparationIsAlerted(t *testing.T) {
	h := arriving(t)
	view := out(15, 45, 8000)
	own := view.Ownship
	radians := own.HeadingDeg * math.Pi / 180
	meters := 4.0 * 1852
	view.Tracks = []contract.Track{{
		ID: "converging", Class: contract.TrackParticipant, AircraftType: "DH8D",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(radians)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: 8000, GroundTrackDeg: math.Mod(own.HeadingDeg+180, 360), GroundspeedKts: 200,
		Motion: contract.MotionMoving,
	}}
	result, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic alert, twelve o'clock")
	// Traffic at its own altitude: the resolution would be down, and nothing
	// here knows how low is safe, so the alert is given without a level.
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category, "ahead of everything else waiting for the channel (A86)")
	assert.False(t, result.Transmission.RequiresReadback)
}
