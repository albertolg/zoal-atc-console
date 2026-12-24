package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
)

// Out of CYUL for KMIA the record still held the same aircraft's departure out
// of CYUL an hour before. Same field, so the airport rule did not clear it, and
// the check-in was answered with that departure's "contact Montreal Center"
// (P28). Tower handing up an aircraft this position already handed on is the
// next departure, and it starts from nothing.
func TestTowerHandingUpAnAircraftAlreadyHandedOnIsANewDeparture(t *testing.T) {
	board := cleared("4776", 12000)
	board.strip.CruiseAltitudeFt = 32000
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	h.World(out(12, 45, 12000))
	_, err = h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Equal(t, "center", departureState(t, h).HandedTo)

	_, err = h.Coordination(context.Background(), towerHandoff("25"))
	require.NoError(t, err)
	fresh := departureState(t, h)
	assert.Empty(t, fresh.HandedTo, "the last departure's handoff is not this one's")
	assert.False(t, fresh.Identified)
	assert.Nil(t, fresh.Climb)
	assert.Equal(t, "25", fresh.DepartureRunway)
	assert.Equal(t, "CYOW", fresh.Facility)

	h.World(out(4, 45, 2500))
	checkIn, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	assert.Contains(t, checkIn.Transmission.Text, "radar contact")
	assert.Contains(t, checkIn.Transmission.Text, "climb and maintain one two thousand")
}

// The same handoff for an aircraft this position is still working changes only
// the runway: a check-in that beat Tower's coordination here is not undone.
func TestTowerHandingUpAnAircraftStillBeingWorkedForgetsNothing(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("4776", 12000),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)

	_, err = h.Coordination(context.Background(), towerHandoff("25"))
	require.NoError(t, err)
	state := departureState(t, h)
	assert.True(t, state.Identified)
	require.NotNil(t, state.Climb)
}
