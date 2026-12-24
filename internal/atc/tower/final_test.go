package tower_test

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// flying adds an airborne aircraft at a place, moving on a true track.
func flying(view contract.WorldView, where, callsign string, trackDeg float64) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: callsign, Callsign: callsign, AircraftType: "DH8D", Class: contract.TrackParticipant,
		LatitudeDeg: places[where][0], LongitudeDeg: places[where][1], AltitudeFtMSL: 700,
		GroundTrackDeg: trackDeg, GroundspeedKts: 142, Motion: contract.MotionMoving,
	})
	return view
}

// bearing is the true course from one place to another.
func bearing(from, to string) float64 {
	lat := (places[from][0] + places[to][0]) / 2 * math.Pi / 180
	east := (places[to][1] - places[from][1]) * math.Cos(lat)
	north := places[to][0] - places[from][0]
	return math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360)
}

// An arrival on a one-mile final holds the departure. At Ottawa a DH8D was a
// mile out on 14, lined up and descending through 700 feet, and the aircraft
// holding short of 14 was told "cleared for takeoff" (FAA JO 7110.65 3-9-6).
func TestADepartureIsHeldForTrafficOnFinal(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(flying(at("holdshort25", true), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "cleared for takeoff")
	assert.Equal(t, "TEST123, hold short of runway two five, traffic one mile final.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is not given to a departure the arrival will beat to it")
}

// An aircraft climbing away from the runway is not on final, and neither is
// one passing across the approach.
func TestTrafficNotLinedUpForTheRunwayDoesNotHoldTheDeparture(t *testing.T) {
	for name, track := range map[string]float64{
		"departing away from it": bearing("threshold25", "shortfinal25"),
		"crossing the approach":  math.Mod(bearing("shortfinal25", "threshold25")+90, 360),
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
			h.World(flying(at("holdshort25", true), "shortfinal25", "OTHER1", track))

			result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
		})
	}
}

// Five miles out is far enough to go first.
func TestAnArrivalFiveMilesOutDoesNotHoldTheDeparture(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(flying(at("holdshort25", true), "fivemile25", "FAR1", bearing("fivemile25", "threshold25")))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}
