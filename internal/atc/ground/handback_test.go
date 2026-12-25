package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// HandedToTower means the aircraft was transferred for departure and this
// position has finished with it. Issuing a new taxi must clear it, or this
// position goes on treating the aircraft as gone.

// handedOverOffZeroSeven is a departure from runway 07 that Tower has accepted.
func handedOverOffZeroSeven(t *testing.T, later ...judgementStub) *scenario.Harness {
	t.Helper()
	h := complexGround(t, &speaking{turns: append([]judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "07"}},
	}, later...)})
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	h.World(at("hold07"))
	_, err = h.Pilot(context.Background(), "holding short runway zero seven, test one two three")
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	require.True(t, groundState(t, h).HandedToTower, "gone, for the departure")
	return h
}

// Issuing a taxi takes the aircraft back, so the earlier transfer no longer
// holds.
func TestANewTaxiTakesTheAircraftBackFromTower(t *testing.T) {
	h := handedOverOffZeroSeven(t, judgementStub{
		Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"},
	})

	result, err := h.Pilot(context.Background(), "ground, taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "this position is working the aircraft again")

	state := groundState(t, h)
	assert.False(t, state.HandedToTower, "and is no longer finished with it")
	assert.Empty(t, state.AwayAtTower)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "25", state.Taxi.Destination)
}

// End to end: an aircraft transferred and then taxied again is still handed
// over to cross the runway on its new route.
func TestACrossingOnANewTaxiAfterADepartureIsAnswered(t *testing.T) {
	h := handedOverOffZeroSeven(t,
		judgementStub{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		judgementStub{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	)
	_, err := h.Pilot(context.Background(), "ground, taxi runway two five")
	require.NoError(t, err)

	h.World(at("hold14"))
	_, err = h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	require.Equal(t, "14", groundState(t, h).OfferedToTower, "offered to the position that owns it")

	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission, "the pilot is sent, not left at the line")
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
	assert.Equal(t, "14", groundState(t, h).AwayAtTower)
}

// A crossing request with no new taxi leaves HandedToTower set while a crossing
// offer is outstanding. The offer is the newer fact and must be answered, or it
// stays outstanding with nothing able to clear it.
func TestACrossingOfferIsAnsweredDespiteAStaleTransfer(t *testing.T) {
	h := handedOverOffZeroSeven(t, judgementStub{
		Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"},
	})

	h.World(at("hold14"))
	_, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	state := groundState(t, h)
	require.Equal(t, "14", state.OfferedToTower)
	require.True(t, state.HandedToTower, "and the transfer is still on the books")

	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission, "answered, rather than outstanding forever")
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
}

// A departure transfer for an aircraft already transferred moves nobody.
func TestASecondDepartureTransferIsStillRefused(t *testing.T) {
	h := handedOverOffZeroSeven(t)

	again, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "ground_handoff_not_outstanding", again.NoActionReason)
}
