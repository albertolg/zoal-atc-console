package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// onFinalTo07 is an arrival this far out on final to 07, the far end of a
// departure off 25: coming straight at it.
func onFinalTo07(view contract.WorldView, meters float64) contract.WorldView {
	from, to := places["threshold25"], places["threshold07"]
	point := geo.At(from[0], from[1])
	length := point.SurfaceMeters(geo.At(to[0], to[1]))
	at := alongRunway25(length + meters)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "ai:arrival", FlightID: "ai:arrival", Callsign: "SWA873", AircraftType: "A321", Class: contract.TrackParticipant,
		LatitudeDeg: at[0], LongitudeDeg: at[1], AltitudeFtMSL: 2600, GroundspeedKts: 150,
		Motion: contract.MotionMoving, GroundTrackDeg: bearing("threshold07", "threshold25"),
	})
	return view
}

// At San Diego the runway in use turned from 27 to 09 with arrivals still on
// final to 27, and a departure was cleared off 09 toward an A321 three miles
// out. An arrival on final to the far end is held against a departure out to
// ten miles, because the two close at both their speeds.
func TestNoTakeoffTowardAnArrivalOnFinalToTheFarEnd(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(onFinalTo07(at("holdshort25", true), 6*1852))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold short of runway two five")
	assert.NotContains(t, result.Transmission.Text, "cleared for takeoff")
}

func TestAnArrivalFarOutOnFinalToTheFarEndDoesNotHoldADeparture(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(onFinalTo07(at("holdshort25", true), 12*1852))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "cleared for takeoff")
}
