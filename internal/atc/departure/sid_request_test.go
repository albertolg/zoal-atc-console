package departure_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// vectoredOffTheSID is a departure checked in off TEST5's vector leg and not
// yet read back, saying next whatever the scenario has it say.
func vectoredOffTheSID(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "TEST5"
	board.strip.DepartureTransition = "TUKIR"
	board.strip.Route = "TEST5 TUKIR Q806 ILUSI TICAT1"
	model := &speaking{turns: append([]judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
	}, next...)}
	h := working(t, departure.Dependencies{
		Model: model, Airports: legsSID(), Airspace: terminal(), Strips: board, Fixes: fixes(),
	})
	_, err := h.Coordination(context.Background(), towerHandoff("25"))
	require.NoError(t, err)
	h.World(out(2, 45, 1500))
	checked, err := h.Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.Contains(t, checked.Transmission.Text, "vectors to ILUSI")
	return h
}

// Off CYYZ 33R on the AVSEP seven, ACA122 was given "vectors to TETAD", never
// turned, and asked for direct AVSEP. It was told "vectors to MUSIT" — the
// first fix after the procedure — and then "proceed direct MUSIT, resume own
// navigation". Clear of the field, a request for direct on the procedure's
// vector is the direct the vector would have ended in.
func TestADirectRequestOnTheSIDVectorRejoinsTheProcedure(t *testing.T) {
	h := vectoredOffTheSID(t, judgementStub{Intent: "vector_request", Confidence: 0.94})

	result, err := h.World(out(8, 230, 4800)).Pilot(context.Background(), "request direct")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct ILUSI, resume the TEST five departure.", result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "TUKIR", "not past the procedure")
}

// Still close in, it is a heading toward the fix the procedure rejoins at.
func TestAVectorRequestCloseInTurnsTowardTheProceduresFix(t *testing.T) {
	h := vectoredOffTheSID(t, judgementStub{Intent: "vector_request", Confidence: 0.94})

	result, err := h.World(out(3, 230, 2200)).Pilot(context.Background(), "request vectors")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "vectors to ILUSI")
	state := departureState(t, h)
	require.NotNil(t, state.Vector)
	assert.Equal(t, "TEST5", state.Vector.Procedure)
}

// A delivery result that never comes is not waited for forever. Out of
// Toronto the aircraft reconnected three seconds after a correction was
// queued, no result came for it, and this position answered "not yet heard"
// every twenty seconds for the rest of the climb.
func TestAnInstructionWhoseDeliveryResultIsLostIsSaidAgain(t *testing.T) {
	h := vectoredOffTheSID(t)
	overdue := departureState(t, h).Vector.ID + ":readback"

	waiting, err := h.Advance(readbackWindow).
		TimerID(context.Background(), overdue, "departure.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission, "the result may still be on its way")

	result, err := h.Advance(90*time.Second).
		TimerID(context.Background(), overdue, "departure.readback_overdue")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, result.NoActionReason)
	assert.Contains(t, result.Transmission.Text, "verify readback")
	assert.Contains(t, result.Transmission.Text, "vectors to ILUSI")
}
