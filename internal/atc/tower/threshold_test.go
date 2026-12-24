package tower_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const ottawaElevationFt = 374

// alongRunway25 is a point a distance down runway 25 from its threshold,
// toward the 07 end (negative is out on the final).
func alongRunway25(meters float64) [2]float64 {
	from, to := places["threshold25"], places["threshold07"]
	point := geo.At(from[0], from[1])
	length := point.SurfaceMeters(geo.At(to[0], to[1]))
	f := meters / length
	return [2]float64{from[0] + (to[0]-from[0])*f, from[1] + (to[1]-from[1])*f}
}

var (
	threshold25 = geo.At(places["threshold25"][0], places["threshold25"][1])
	course25    = threshold25.BearingTo(geo.At(places["threshold07"][0], places["threshold07"][1]))
)

// clearedToLandKnowingTheField is clearedToLand with the field's elevation
// published, which is what lets a target's height be read.
func clearedToLandKnowingTheField(t *testing.T) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"},
	}}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(),
		Stations: stations(), Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", ElevationFt: ottawaElevationFt}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
	h.World(at("fivemile25", false))
	_, err := h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)
	return h
}

// arriving is the arrival this far out on the final to 25, at approach speed.
func arriving(nm float64) contract.WorldView {
	point := alongRunway25(-nm * 1852)
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: point[0], LongitudeDeg: point[1], AltitudeFtMSL: ottawaElevationFt + nm*318,
		HeadingDeg: course25, GroundspeedKts: 111,
	}}
}

func withTrack(view contract.WorldView, track contract.Track) contract.WorldView {
	view.Tracks = append(view.Tracks, track)
	return view
}

// Into Springfield on 14 November AAL4393 was sent around at two miles for
// "traffic on the runway". OZT282 was 1,254 metres down it, 250 feet up and
// climbing at 67 knots: a departure that was past the far end before the
// arrival was a mile out. 3-10-3 asks about the moment the arrival crosses the
// threshold, and by then it was separated.
func TestAnAirborneDepartureAheadIsNotTrafficOnTheRunway(t *testing.T) {
	h := clearedToLandKnowingTheField(t)
	for _, nm := range []float64{2, 0.9, 0.5} {
		// Both keep flying: the arrival at 111 knots, the departure at 67.
		seconds := (2 - nm) * 1852 / (111 * 1852 / 3600.0)
		point := alongRunway25(1254 + 67*1852/3600.0*seconds)
		climbing := contract.Track{
			ID: "track-OZT282", Callsign: "OZT282", LatitudeDeg: point[0], LongitudeDeg: point[1],
			AltitudeFtMSL: ottawaElevationFt + 250, GroundTrackDeg: course25, GroundspeedKts: 67,
		}
		result, err := h.World(withTrack(arriving(nm), climbing)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "go around", "%.1f NM", nm)
		}
	}
	assert.False(t, towerState(t, h).GoAroundIssued)
}

// An aircraft that has landed and is still rolling out is the arrival's to
// wait for, not to be sent around for, until it is too late to wait: the
// landed aircraft has the time a mile of final gives it to turn off.
func TestALandedAircraftStillRollingOutIsAGoAroundOnlyLate(t *testing.T) {
	h := clearedToLandKnowingTheField(t)
	point := alongRunway25(900)
	rolling := contract.Track{
		ID: "track-GABCD", Callsign: "GABCD", LatitudeDeg: point[0], LongitudeDeg: point[1],
		AltitudeFtMSL: ottawaElevationFt, OnGround: true, GroundTrackDeg: course25, GroundspeedKts: 40,
	}

	early, err := h.World(withTrack(arriving(1.8), rolling)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "1.8 miles out, it still has time to turn off")

	late, err := h.World(withTrack(arriving(0.8), rolling)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, late.Transmission)
	assert.Contains(t, late.Transmission.Text, "go around")
}

// Into Toronto POE604 circled the field at its capture level for fifteen
// minutes, crossing 05/23 every lap, and Tower sent POE2616 and then AC252
// around for "traffic on the runway" (#1188). An aircraft crossing the runway
// at 1,500 feet is flying over it.
func TestAnAircraftCirclingOverTheFieldIsNotTrafficOnTheRunway(t *testing.T) {
	h := clearedToLandKnowingTheField(t)
	point := alongRunway25(900)
	circling := contract.Track{
		ID: "track-POE604", Callsign: "POE604", LatitudeDeg: point[0], LongitudeDeg: point[1],
		AltitudeFtMSL: ottawaElevationFt + 1500, GroundTrackDeg: course25 + 90, GroundspeedKts: 180,
	}
	for _, nm := range []float64{0.9, 0.5} {
		result, err := h.World(withTrack(arriving(nm), circling)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "go around", "%.1f NM", nm)
		}
	}
	assert.False(t, towerState(t, h).GoAroundIssued)
}

// A departure still low over the runway that will not be 6,000 feet down it
// by the time the arrival crosses the threshold is still in the way.
func TestADepartureThatWillNotBeFarEnoughIsStillTraffic(t *testing.T) {
	h := clearedToLandKnowingTheField(t)
	point := alongRunway25(300)
	slow := contract.Track{
		ID: "track-SLOW", Callsign: "SLOW1", LatitudeDeg: point[0], LongitudeDeg: point[1],
		AltitudeFtMSL: ottawaElevationFt + 120, GroundTrackDeg: course25, GroundspeedKts: 60,
	}
	result, err := h.World(withTrack(arriving(0.6), slow)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "go around")
}
