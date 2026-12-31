package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// SWA2494 crossed Denver's 35L on taxiway ED, 415 metres past the end of it.
var swa2494 = facingAt(39.865000, -104.656200, 270)

func roundTheEndOf35L() contract.Surface {
	return contract.Surface{AirportID: "KDEN", Name: "Denver Intl", Runways: []contract.Runway{
		{WidthFt: 150, Ends: []contract.RunwayEnd{
			{Ident: "17R", LatitudeDeg: 39.8612475, LongitudeDeg: -104.6601603}, {Ident: "35L", LatitudeDeg: 39.8283159, LongitudeDeg: -104.6605585}}},
	}, Nodes: []contract.SurfaceNode{
		{ID: "near", Kind: contract.SurfaceRunwayHold, Runway: "35L", LatitudeDeg: 39.865000, LongitudeDeg: -104.656100},
		{ID: "far", Kind: contract.SurfaceRunwayHold, Runway: "35L", LatitudeDeg: 39.865000, LongitudeDeg: -104.664200},
	}}
}

// arrivalOn is an arrival this many miles from a threshold, at 142 knots.
func arrivalOn(threshold geo.Point, course, miles, elevationFt float64) contract.Track {
	at := threshold.Destination(course+180, miles)
	return contract.Track{
		ID: "track-SWA4569", FlightID: "SWA4569", Callsign: "SWA4569", AircraftType: "B738", Class: contract.TrackParticipant,
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, AltitudeFtMSL: elevationFt + 320*miles,
		GroundspeedKts: 142, GroundTrackDeg: course, VerticalSpeedFpm: -750, Motion: contract.MotionMoving,
	}
}

func finalTo35L(miles float64) contract.Track {
	return arrivalOn(geo.At(39.8283159, -104.6605585), 0.5, miles, denverElevationFt)
}

func crossing35L(t *testing.T, runways *authority, tracks ...contract.Track) (*scenario.Harness, string) {
	t.Helper()
	h := working(t, "KDEN", "KDEN_TWR", tower.Dependencies{
		Model: judging("crossing_request", 0.95, map[string]string{"runway": "35L"}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return roundTheEndOf35L(), true, nil
		}),
		Runways: runways, Stations: stations(),
	})
	_, err := h.Coordination(t.Context(), lentToCross("35L", "Gate C23"))
	require.NoError(t, err)
	result := checksIn(t, h.World(contract.WorldView{Ownship: swa2494, Tracks: tracks}))
	require.NotNil(t, result.Transmission)
	return h, result.Transmission.Text
}

// SWA4569 was three miles out when SWA2494 was cleared across. It was sent around a mile out,
// with SWA2494 still on its way to the other side.
func TestACrossingRoundTheEndIsNotGivenToOneAnArrivalWouldGoAroundFor(t *testing.T) {
	for name, test := range map[string]struct {
		miles float64
		says  string
	}{
		"three miles out":           {3.02, "hold short of runway three five left, traffic three mile final"},
		"not over by a mile out":    {3.42, "hold short of runway three five left, traffic three mile final"},
		"over before it is so near": {3.6, "cross runway three five left"},
	} {
		t.Run(name, func(t *testing.T) {
			_, said := crossing35L(t, newAuthority(), finalTo35L(test.miles))
			assert.Contains(t, said, test.says)
		})
	}
	t.Run("over the pavement three miles are enough", func(t *testing.T) {
		view := seenFrom(inTheLine)
		view.Tracks = append(view.Tracks, arrivalOn(geo.At(25.8007005, -80.3014304), 87.3, 3.2, 8))
		h := miamiTower(t, newAuthority(), "CROSS1", "crossing_request")
		_, err := h.Coordination(t.Context(), lentToCross("8R", "gate"))
		require.NoError(t, err)
		assert.Contains(t, checksIn(t, h.World(view)).Transmission.Text, "cross runway zero eight right")
	})
}

// The turn holds departures short, which is no use to a crossing that waits for an arrival.
func TestACrossingWaitingForAnArrivalHasNoTurnAgainstDepartures(t *testing.T) {
	rolling := contract.Track{
		ID: "track-AHEAD", Class: contract.TrackParticipant, Callsign: "AHEAD", LatitudeDeg: 39.8400, LongitudeDeg: -104.66042,
		OnGround: true, Motion: contract.MotionMoving, GroundspeedKts: 100, GroundTrackDeg: 0.5,
	}
	for miles, turn := range map[float64]bool{3.42: false, 3.8: true} {
		runways := newAuthority()
		h, said := crossing35L(t, runways, rolling, finalTo35L(miles))
		require.Contains(t, said, "hold short")
		keepsReporting(t, h, 5*time.Minute)
		_, begun := runways.held("KDEN crossing turn", "17R/35L")
		assert.Equal(t, turn, begun, "an arrival %.2f miles out", miles)
	}
}
