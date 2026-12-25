package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Traffic far along the route does not keep the aircraft at its gate. It is
// taxied, and stopped behind anything it closes on.
func TestTrafficFarAlongTheRouteDoesNotHoldTheTaxi(t *testing.T) {
	zones := newAuthority()
	far := target("ts106", "a3", scenarioNow)
	far.Identification = contract.IdentificationCorrelated
	far.Motion = contract.MotionMoving
	far.GroundTrackDeg = 225

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", far))
	result, err := h.Pilot(t.Context(), "ground, ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "taxi to runway two five")
	assert.NotContains(t, result.Transmission.Text, "hold position")
}

// unknownOnA2 is a target nobody can identify, on the route to runway 25.
func unknownOnA2(at time.Time) contract.Track {
	unknown := target("unknown-1", "a2", at)
	unknown.Identification = contract.IdentificationNone
	return unknown
}

// heldForAnUnknown is an aircraft that asked to taxi to runway 25 and was told
// to hold position for an unidentified target.
func heldForAnUnknown(t *testing.T) (*scenario.Harness, *authority) {
	t.Helper()
	zones := newAuthority()
	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12", unknownOnA2(scenarioNow)))
	held, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	return h, zones
}

// A taxi held for traffic is issued once the traffic has gone, without the
// pilot asking again.
func TestAHeldTaxiIsIssuedOnceTheTrafficClears(t *testing.T) {
	h, _ := heldForAnUnknown(t)

	still, err := h.World(seeing("gate12", unknownOnA2(scenarioNow))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "still blocked: the pilot was told once")

	released, err := h.World(seeing("gate12")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, released.Transmission)
	assert.Contains(t, released.Transmission.Text, "taxi to runway two five")
	assert.NotNil(t, groundState(t, h).Taxi)
}

// The queue at the runway is Tower's, so Ground does not add a spacing hold to
// its handoff there.
func TestNoSpacingHoldInTheQueueAtTheRunway(t *testing.T) {
	h := taxiing(t)
	queue := ahead("a4", "hold25", 80)
	queue.Ownship.GroundspeedKts = 15
	result, err := h.World(queue).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "hold position")
	}
	assert.Empty(t, groundState(t, h).SpacingHeld)
}

// A hold whose blocking pavement has no name to give is still a hold: Ground
// remembers it and resumes the taxi.
func TestAHoldWithNoPlaceToNameIsStillAHold(t *testing.T) {
	zones := newAuthority()
	zones.fail = true

	h := complexGroundHolding(t, taxiRequest(), zones)
	h.World(seeing("gate12"))
	held, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")
	assert.True(t, groundState(t, h).Held)

	menu, _, err := h.Menu(t.Context())
	require.NoError(t, err)
	_, expected := menu.Expected()
	assert.False(t, expected, "the request is open: there is nothing for the pilot to ask")

	zones.fail = false
	released, err := h.World(seeing("gate12")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, released.Transmission, "the taxi follows unasked")
	assert.Contains(t, released.Transmission.Text, "taxi to runway two five")
	assert.False(t, groundState(t, h).Held)
}

// A request held for traffic does not lapse with the ordinary request window.
// It is answered by the taxi however long the traffic takes.
func TestAHeldTaxiOutlastsTheRequestWindow(t *testing.T) {
	h, _ := heldForAnUnknown(t)

	h.Advance(20 * time.Minute)
	still, err := h.World(seeing("gate12", unknownOnA2(scenarioNow.Add(20*time.Minute)))).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission)
	assert.NotEqual(t, "ground_held_request_expired", still.Outcome.NoActionReason)

	released, err := h.World(seeing("gate12")).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, released.Transmission, "twenty minutes on, the taxi still follows unasked")
	assert.Contains(t, released.Transmission.Text, "taxi to runway two five")
}

// A hold position given in answer to a new taxi request replaces the
// instruction in force, and the request is answered when the way clears.
func TestARequestHeldWhileTaxiingIsAnsweredOnceTheWayClears(t *testing.T) {
	zones := newAuthority()
	h := complexGroundHolding(t, &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "north ramp"}},
	}}, zones)
	h.World(seeing("gate12"))

	first, err := h.Pilot(t.Context(), "ground, taxi to runway two five")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	require.Contains(t, first.Transmission.Text, "taxi to runway two five")

	// Another aircraft is coming off the north ramp toward the route there.
	zones.give(contract.Segment("FAA-COMPLEX", "other", "FAA_COMPLEX_NRAMP", "FAA_COMPLEX_A2"))
	held, err := h.Pilot(t.Context(), "ground, request taxi to the north ramp instead")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold position")

	state := groundState(t, h)
	assert.Nil(t, state.Taxi, "hold position replaced the taxi to two five")
	assert.NotContains(t, zones.places("flight-1"), "intersection:FAA_COMPLEX_H14",
		"and its pavement went with it")

	still, err := h.World(seeing("gate12")).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "still blocked: the pilot was told once")

	require.NoError(t, zones.Release(t.Context(), "FAA-COMPLEX", "other"))
	released, err := h.World(seeing("gate12")).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, released.Transmission, "the way is clear and the held request is answered unasked")
	assert.Contains(t, released.Transmission.Text, "North Ramp")
	assert.NotContains(t, released.Transmission.Text, "hold position")
}
