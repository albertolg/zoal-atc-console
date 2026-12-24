package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// G37. HandedToTower means "transferred for departure, this position is
// finished", and within one flight nothing cleared it.
//
// A live aircraft sat at a hold line because of it. It had been handed to
// Tower under an earlier build, the console was rebuilt under it, and that one
// surviving boolean then refused every crossing: the pilot asked, Tower agreed
// to take them, and handoffAccepted dropped it as "the aircraft has already
// gone" eight times running. Nothing was able to release it.
//
// G34 fixed the same field across flight sessions and this is the other half,
// inside one. The rebuild is how it was found rather than what caused it: an
// aeroplane that is transferred and then taxied again — back to the gate, to a
// different runway, for any reason at all — carried it for the rest of the
// session.

// handedOverOffZeroSeven is a departure transferred to Tower, which is the
// state that used to be permanent.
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

// Issuing a taxi is this position taking the aircraft. Everything about having
// given it away stops being true, and that is the fix: the flag has an end.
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

// End to end, which is the failure the pilot actually flew: transferred, taxied
// again, and the runway in the way of the new route is crossed rather than sat
// at. Before this, the acceptance was dropped and the aeroplane stopped.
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

// The asymmetry on its own, and it is reachable rather than defensive. An
// aircraft still carrying a transfer whose pilot asks this position to cross
// something gets an offer recorded with a crossing purpose and no taxi to clear
// the flag. The two cannot both be true of an aeroplane Ground is working, and
// the offer is the newer fact: refusing it leaves the offer outstanding with
// nothing able to answer it, which is the deadlock.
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

// A departure transfer for an aircraft this position has already finished with
// still moves nobody, which is what the asymmetry has to leave standing.
func TestASecondDepartureTransferIsStillRefused(t *testing.T) {
	h := handedOverOffZeroSeven(t)

	again, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "ground_handoff_not_outstanding", again.NoActionReason)
}
