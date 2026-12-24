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

// Out of Montreal AC21 asked to taxi and was held for TS106, an A321 taxiing
// the other way on E more than a kilometre off. Traffic that far along the
// route is not a reason to keep the aircraft at its gate: it is sent, and
// stopped behind anything it closes on.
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
// to hold position for it.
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

// "Hold position, traffic on E" is followed by the taxi once the traffic has
// gone, unasked. Out of Montreal it never was: the pilot read the hold back,
// heard nothing, and asked again a minute and a half later.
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

// The queue at the runway is Tower's. Out of Montreal AC21 rolled up behind a
// DH8D at the hold line and heard "hold position, DH8D ahead" and "contact
// Tower" two seconds apart.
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

// Out of Toronto ROU1958 was refused its route because another departure held
// part of it, on a connector with no name. Ground said "hold position,
// traffic", wrote down no pavement, and so forgot the hold at once: it never
// resumed the taxi, and its menu asked the pilot for the taxi call again, which
// the pilot made, eighteen times in nine minutes. A hold with nowhere to name
// is still a hold.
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

// Into Toronto on 2 December ROU1642 and UAL2603 were told "hold position,
// traffic", and five minutes later the request they were held on lapsed with
// both still holding. Ground never sent either, and every report after that
// was "held request expired" for most of an hour. A hold for traffic is
// answered by the taxi however long the traffic takes.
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

// Into Atlanta on 4 December DAL1237, cleared to T1, asked for F9 instead and
// was told "hold position, traffic". The T1 instruction stayed in force, so
// Ground watched the aircraft as a taxi underway and never came back to the
// request it had held: the pilot sat for three minutes and asked again. Hold
// position replaces the instruction, and the request is answered when the way
// clears, as any other held request is.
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

	// Somebody is coming off the north ramp toward the route there.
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
