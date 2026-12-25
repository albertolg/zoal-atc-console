package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Only one departure waits on the runway at a time. With the spot taken by
// another flight, the second holds short; once it is given back the held
// departure is lined up without having to call again.
func TestASecondDepartureIsNotLinedUpWhereTheFirstIsWaiting(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	runways.givenTo("SWA2527", contract.LineUpSpot("25"), "line_up")
	h.World(rollingOn(at("holdshort25", true), "JZA123"))

	held, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic departing.", held.Transmission.Text)

	require.NoError(t, runways.Release(context.Background(), "CYOW", contract.LineUpSpot("25"), "SWA2527"))
	lined, err := h.World(rollingOn(at("holdshort25", true), "JZA123")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, lined.Transmission)
	assert.Equal(t, "TEST123, runway two five, line up and wait.", lined.Transmission.Text)
	spot, taken := runways.held("CYOW", contract.LineUpSpot("25"))
	require.True(t, taken)
	assert.NotEqual(t, "SWA2527", spot.FlightID)
}

// The spot goes back when the waiting aircraft is cleared for takeoff, so the
// next departure can line up behind it on its roll.
func TestATakeoffClearanceGivesTheLineUpSpotBack(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	runways.givenTo("another-flight", "07/25", "departure")
	h.World(at("holdshort25", true))
	lined, err := h.Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.Contains(t, lined.Transmission.Text, "line up and wait")
	_, taken := runways.held("CYOW", contract.LineUpSpot("25"))
	require.True(t, taken, "lined up, the spot is this aircraft's")
	readsBackLineUp(t, h)

	require.NoError(t, runways.Release(context.Background(), "CYOW", "07/25", "another-flight"))
	cleared, err := h.World(at("threshold25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	_, taken = runways.held("CYOW", contract.LineUpSpot("25"))
	assert.False(t, taken, "cleared, it is no longer waiting there")
}

// A departure cleared for takeoff from its hold line still has to go through
// the spot, so nobody else is lined up there until it is on the runway. At Los
// Angeles two from neighbouring entries met on the threshold.
func TestADepartureClearedFromTheHoldLineKeepsTheSpotUntilItIsOnTheRunway(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	cleared, err := h.World(at("holdshort25", true)).Pilot(context.Background(), "ready for departure runway two five")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	_, taken := runways.held("CYOW", contract.LineUpSpot("25"))
	assert.True(t, taken, "cleared, and still at the hold line")

	_, err = h.World(at("holdshort25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, taken = runways.held("CYOW", contract.LineUpSpot("25"))
	assert.True(t, taken, "it has not moved yet")

	_, err = h.World(at("threshold25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, taken = runways.held("CYOW", contract.LineUpSpot("25"))
	assert.False(t, taken, "on the runway, where the next departure can see it")
}
