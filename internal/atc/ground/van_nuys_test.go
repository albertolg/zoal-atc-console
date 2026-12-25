package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A claimed callsign with the right number and garbled letters is this aircraft
// when no other aircraft there has that number.
func TestTheRightNumberWithGarbledLettersIsThisAircraft(t *testing.T) {
	for _, claimed := range []string{"14", "foxtrabro 14", "puck trout bravo 14", "bravo 14", "foxtrot 14"} {
		t.Run(claimed, func(t *testing.T) {
			h := taxiingAs(t, "FB14", claimed)
			result, err := h.Pilot(context.Background(), claimed+", request taxi to runway zero seven")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.NotContains(t, result.Transmission.Text, "verify callsign")
			_, _, refused := identityRefused(t, result)
			assert.False(t, refused)
		})
	}
}

// The number is not enough when another aircraft in reach has the same one, or
// when the letters are said cleanly and are another callsign's. A different
// number is never this aircraft.
func TestTheNumberAloneIsNotEnoughWhereItCouldBeSomebodyElse(t *testing.T) {
	t.Run("another fourteen nearby", func(t *testing.T) {
		h := taxiingAs(t, "FB14", "foxtrabro 14")
		world := at("gate12")
		world.Tracks = append(world.Tracks, contract.Track{
			ID: "other", Callsign: "XY14", Class: contract.TrackParticipant, OnGround: true,
			LatitudeDeg: world.Ownship.LatitudeDeg + 0.01, LongitudeDeg: world.Ownship.LongitudeDeg,
		})
		h.World(world)
		result, err := h.Pilot(context.Background(), "foxtrabro 14, request taxi to runway zero seven")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, "verify callsign")
	})
	for _, claimed := range []string{"delta 14", "DAL14", "alpha charlie 14", "foxtrabro 41", "foxtrabro 114"} {
		t.Run(claimed, func(t *testing.T) {
			h := taxiingAs(t, "FB14", claimed)
			result, err := h.Pilot(context.Background(), claimed+", request taxi to runway zero seven")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, "verify callsign")
		})
	}
}

// "Clearance for takeoff" asked of Ground while taxiing out is not a request
// for an IFR clearance. The pilot is told the instruction in force, not sent to
// Delivery.
func TestATakeoffClearanceAskedOfGroundOnTheWayOutIsNotSentToDelivery(t *testing.T) {
	h := groundWith(t, withDelivery(), taxiingToTwoFive(judgementStub{Intent: "clearance_request", Confidence: 0.9}))
	_, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, groundState(t, h).Taxi)

	result, err := h.Pilot(context.Background(), "test one two three, requesting clearance for takeoff")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "Clearance Delivery")
	assert.Contains(t, result.Transmission.Text, "runway two five")
}

// While held for spacing, the instruction in force is the hold.
func TestATakeoffClearanceAskedWhileHeldForSpacingIsTheHold(t *testing.T) {
	h := heldForSpacing(t, judgementStub{Intent: "clearance_request", Confidence: 0.9})

	result, err := h.Pilot(context.Background(), "test one two three, requesting clearance for takeoff")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold position, A339 ahead.", result.Transmission.Text)
}

// A pilot who asks about the delay while held for spacing is told the hold, not
// the hold short at the end of the taxi.
func TestTheHoldUpAskedAboutWhileHeldForSpacingIsTheHold(t *testing.T) {
	for _, element := range []string{"", "hold_short"} {
		t.Run(element, func(t *testing.T) {
			slots := map[string]string{}
			if element != "" {
				slots["element"] = element
			}
			h := heldForSpacing(t, judgementStub{Intent: "question", Confidence: 0.9, Slots: slots})

			result, err := h.Pilot(context.Background(), "test one two three, requesting status on the hold-up")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, hold position, A339 ahead.", result.Transmission.Text)
		})
	}
}
