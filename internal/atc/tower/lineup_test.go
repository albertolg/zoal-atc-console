package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// rollingOn adds a departure on its takeoff roll along the runway.
func rollingOn(view contract.WorldView, callsign string) contract.WorldView {
	view.Tracks = append(view.Tracks, contract.Track{
		ID: callsign, Callsign: callsign, Class: contract.TrackParticipant,
		LatitudeDeg: places["onrunway"][0], LongitudeDeg: places["onrunway"][1],
		OnGround: true, GroundspeedKts: 110, Motion: contract.MotionMoving,
		GroundTrackDeg: bearing("threshold25", "threshold07"),
	})
	return view
}

// A departure behind one on its roll lines up and waits rather than holding
// short (FAA JO 7110.65 3-9-4): it is on the pavement, ready, and not cleared.
func TestADepartureBehindOneRollingLinesUpAndWaits(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(rollingOn(at("holdshort25", true), "JZA123"))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryClearance, result.Transmission.Category)
}

// Something stopped on the runway is not a departure to line up behind.
func TestAnAircraftStoppedOnTheRunwayStillHoldsADepartureShort(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(withTraffic(at("holdshort25", true), "onrunway", "GABCD"))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold short of runway two five")
}

// Lined up, the aircraft is cleared for takeoff by this position the moment
// the runway is its — without having to ask again. Until then it waits.
func TestALinedUpAircraftIsClearedWhenTheRunwayIsItsOwn(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	runways.givenTo("another-flight", "07/25", "departure")
	h.World(at("holdshort25", true))
	lined, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	readsBackLineUp(t, h)

	onTheRunway := at("threshold25", true)
	waiting, err := h.World(onTheRunway).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission, "the aircraft ahead still has the runway")
	assert.Equal(t, "tower_line_up_runway_still_held", waiting.NoActionReason)

	require.NoError(t, runways.Release(context.Background(), "CYOW", "07/25", "another-flight"))
	cleared, err := h.World(onTheRunway).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "runway two five")
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	state := towerState(t, h)
	require.NotNil(t, state.Clearance)
	assert.Equal(t, tower.ClearanceTakeoff, state.Clearance.Kind)
	assert.Equal(t, "07/25", state.HoldsPavement)
}

// Never lined up in front of an arrival: traffic on final is still a hold short.
func TestNoLineUpInFrontOfAnArrival(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := rollingOn(at("holdshort25", true), "JZA123")
	h.World(flying(view, "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))

	result, err := h.Pilot(context.Background(), "ready for departure")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "hold short of runway two five, traffic one mile final")
}
