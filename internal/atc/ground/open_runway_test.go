package ground_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// onMike is an aircraft southbound on Mike at Denver, 183 m west of 35L, and the one that
// stood ahead of it.
func onMike(latitudeDeg, longitudeDeg, aheadDeg, speedKts float64, seen time.Time) contract.WorldView {
	view := standingAt(latitudeDeg, longitudeDeg)
	view.Ownship.HeadingDeg, view.Ownship.GroundspeedKts = 180.5, speedKts
	view.Tracks = []contract.Track{{
		ID: "ahead", FlightID: "ahead", Callsign: "AHEAD", AircraftType: "A21N", Actor: contract.ActorAircraft,
		LatitudeDeg: aheadDeg, LongitudeDeg: longitudeDeg, OnGround: true,
		Motion: contract.MotionStopped, ObservedAt: seen,
	}}
	return view
}

// At a simulated Denver UAL2159 and UAL405 stood on Mike behind an aircraft that was not
// going, 890 m from one charted place to the next. The nearest was the exit Mike five, on
// the pavement of 35L. Ground gave both a new route from there, "via Mike five, Mike, Mike
// two", and they taxied over the grass side of the exit onto the runway and off it again,
// with no crossing asked for. These are their positions.
func TestARouteDoesNotBeginAcrossARunwaysHoldLine(t *testing.T) {
	for callsign, at := range map[string]struct{ latitudeDeg, longitudeDeg, aheadDeg float64 }{
		"UAL2159": {39.842407, -104.662531, 39.841815},
		"UAL405":  {39.842990, -104.662525, 39.842400},
	} {
		t.Run(callsign, func(t *testing.T) {
			h := denverTo35L(t, newAuthority(), judging("taxi_request", 0.95, map[string]string{"destination": "runway 35L"}))
			start := standingAt(at.latitudeDeg, at.longitudeDeg)
			start.Ownship.HeadingDeg = 180.5
			taxi := issuedTaxi(t, h, start)
			require.Equal(t, "n211", taxi.DestinationNode)
			assert.Equal(t, []string{"n575", "n565"}, taxi.Path[:2], "along Mike, which it is on")
			for _, exit := range []string{"n204", "n203", "n202", "n201"} {
				assert.NotContains(t, taxi.Path, exit, "Mike five leads onto 35L")
			}
			before := slices.Clone(taxi.Path)

			held, err := h.World(onMike(at.latitudeDeg, at.longitudeDeg, at.aheadDeg, 12, scenarioNow)).
				WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, held.Transmission)
			require.Contains(t, held.Transmission.Text, "hold position")

			h.Advance(4 * time.Minute)
			still, err := h.World(onMike(at.latitudeDeg, at.longitudeDeg, at.aheadDeg, 0, scenarioNow.Add(4*time.Minute))).
				WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			if still.Transmission != nil {
				assert.NotContains(t, still.Transmission.Text, "new route")
			}
			assert.Equal(t, before, groundState(t, h).Taxi.Path)
			assert.NotEmpty(t, groundState(t, h).SpacingHeld)

			// The one ahead goes, as it did, and that ends the hold.
			going := onMike(at.latitudeDeg, at.longitudeDeg, at.aheadDeg-0.002, 0, scenarioNow.Add(4*time.Minute))
			going.Tracks[0].Motion, going.Tracks[0].GroundspeedKts, going.Tracks[0].GroundTrackDeg = contract.MotionMoving, 15, 180.5
			gone := clearForLongEnough(t, h, going)
			require.NotNil(t, gone.Transmission)
			assert.Contains(t, gone.Transmission.Text, "continue taxi")
		})
	}
}
