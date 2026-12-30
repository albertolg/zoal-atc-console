package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
)

// met puts another aircraft where a recording had it: so many degrees of latitude
// and longitude from this one, corrected for how far north the field is.
func met(view contract.WorldView, flightID string, north, east, altitudeFt, trackDeg, speedKts float64) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "participant:" + flightID, FlightID: flightID, Class: contract.TrackParticipant, AircraftType: "B739",
		LatitudeDeg: view.Ownship.LatitudeDeg + north, LongitudeDeg: view.Ownship.LongitudeDeg + east,
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: trackDeg, GroundspeedKts: speedKts, Motion: contract.MotionMoving,
	})
	return view
}

// AAL1682 left Chicago for ten thousand feet and was climbed through SKW5241,
// crossing its way at four thousand: they passed at 1.2 miles. It is climbed as far
// as is clear beneath, and the rest is owed.
func TestADepartureIsNotClimbedThroughTheLevelOfTrafficItMeets(t *testing.T) {
	own := squawking(out(8, 171.7, 1905), 1541)
	own.Ownship.GroundspeedKts = 232.7
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"altitude_ft": "10000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("1541", 10000), Levels: bookWith("skw5241", 4000),
	})
	h.World(met(own, "skw5241", -0.1155, -0.1246, 4000, 76.2, 210))

	result, err := h.Pilot(context.Background(), "departure, one thousand nine hundred for one zero thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain three thousand, expect higher")
	assert.Equal(t, 10000, departureState(t, h).WantedFt, "owed, and given once the traffic is by")
}
