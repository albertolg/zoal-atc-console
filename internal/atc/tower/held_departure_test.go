package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// At Ottawa the departure was held short for traffic on a two-mile final, the
// DH8D landed and turned off, and nothing more was said until the pilot asked
// again four minutes later. A tower works its departure queue: line up and
// wait behind the landing traffic once it is rolling out, then cleared for
// takeoff once the runway is free.
func TestAHeldDepartureIsLinedUpAndClearedAsTheArrivalLands(t *testing.T) {
	h, runways := ottawa(t, readyThenReadsBack("25"))
	waiting := at("holdshort25", true)

	h.World(flying(waiting, "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))
	held, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.Equal(t, "TEST123, hold short of runway two five, traffic one mile final.", held.Transmission.Text)
	require.NotNil(t, towerState(t, h).HeldShort)

	// Still on final: nothing yet.
	still, err := h.World(flying(waiting, "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25"))).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)

	// Landed and rolling out: line up and wait behind it.
	lined, err := h.World(rollingOn(waiting, "PD2238")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, lined.Transmission, "the pilot is not left at the line")
	assert.Equal(t, "TEST123, runway two five, line up and wait.", lined.Transmission.Text)
	assert.Equal(t, tower.ClearanceLineUp, towerState(t, h).Clearance.Kind)
	readsBackLineUp(t, h)

	// Off the runway: cleared for takeoff, unasked.
	cleared, err := h.World(at("threshold25", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "runway two five")
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	_, holding := runways.held("CYOW", "07/25")
	assert.True(t, holding)
}

// Where the arrival is already off the runway by the next report, the held
// departure is cleared straight away.
func TestAHeldDepartureIsClearedOnceTheRunwayIsFree(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	waiting := at("holdshort25", true)
	h.World(flying(waiting, "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))
	_, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)

	cleared, err := h.World(waiting).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
	assert.Nil(t, towerState(t, h).HeldShort)
}

// A departure that has taxied away from the line is not waiting for this
// runway any more.
func TestADepartureThatTaxiedAwayIsNotCleared(t *testing.T) {
	h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	h.World(flying(at("holdshort25", true), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25")))
	_, err := h.Pilot(context.Background(), "holding short two five, ready")
	require.NoError(t, err)

	result, err := h.World(at("taxiwayclear", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_held_departure_not_at_the_runway", result.NoActionReason)
}
