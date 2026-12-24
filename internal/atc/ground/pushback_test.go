package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Pushback (#1068): Ground approves the push off a stand, holds it for
// traffic, and the taxi that follows starts where the push ended, ahead of the
// nose, rather than with a turn round at the gate.

// atGate is the aircraft parked nose-in at Gate 12, facing south, with the
// lead-in to Alpha behind it.
func atGate() contract.WorldView {
	world := at("gate12")
	world.Ownship.HeadingDeg = 180
	return world
}

// pushedTo is the aircraft stopped at the end of its push, at A1, facing the
// way its push said.
func pushedTo(facingDeg float64) contract.WorldView {
	world := at("a1")
	world.Ownship.HeadingDeg = facingDeg
	return world
}

func pushbackElement(t *testing.T, transmission *contract.Transmission) contract.Element {
	t.Helper()
	require.NotNil(t, transmission)
	for _, element := range transmission.Elements {
		if element.Kind == contract.ElementPushback {
			require.NoError(t, element.Validate())
			return element
		}
	}
	t.Fatalf("no pushback element in %q", transmission.Text)
	return contract.Element{}
}

func TestAPushIsApprovedOffAGateAndTheTaxiStartsWhereItEnded(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(atGate())

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "pushback", expectedKey(menu), "at a gate facing the terminal the call is for a push")

	approved, err := h.Press(ctx, "pushback")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved, tail ")
	assert.NotContains(t, approved.Transmission.Text, "taxi")
	push := pushbackElement(t, approved.Transmission)
	assert.Equal(t, "Gate 12", push.Fix)
	require.Len(t, push.Route, 2, "from the gate back to Alpha")
	assert.InDelta(t, places["gate12"][0], push.Route[0].LatitudeDeg, 1e-9)
	assert.InDelta(t, places["a1"][0], push.Route[1].LatitudeDeg, 1e-9)
	a1, a2 := geo.At(places["a1"][0], places["a1"][1]), geo.At(places["a2"][0], places["a2"][1])
	assert.InDelta(t, a1.BearingTo(a2), *push.FacingDeg, 0.5, "nose toward runway 14, the way it will taxi")

	state := groundState(t, h)
	require.NotNil(t, state.Pushback)
	assert.True(t, state.Pushback.Approved)

	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu), "nothing to say while the tug is on")

	h.World(pushedTo(*push.FacingDeg))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "taxi_departure", expectedKey(menu), "pushed and stopped, the pilot asks for the taxi")

	taxi, err := h.Press(ctx, "taxi_departure")
	require.NoError(t, err)
	require.NotNil(t, taxi.Transmission)
	assert.Contains(t, taxi.Transmission.Text, "taxi to runway one four")
	state = groundState(t, h)
	assert.Nil(t, state.Pushback, "the push is over")
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "FAA_COMPLEX_A1", state.Taxi.Path[0], "from the end of the push, not from the gate")
	assert.Equal(t, "FAA_COMPLEX_A2", state.Taxi.Path[1], "ahead of the nose")
}

// A push onto Alpha with an aircraft taxiing along it is held, and approved
// unasked once it has gone.
func TestAPushIsHeldForTrafficAndApprovedWhenItClears(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	world := atGate()
	world.Tracks = []contract.Track{{
		ID: "dal1", FlightID: "dal1", Callsign: "DAL1", Class: contract.TrackParticipant, AircraftType: "B738",
		Identification: contract.IdentificationReported, Actor: contract.ActorAircraft, OnGround: true,
		LatitudeDeg: places["a1"][0] + 0.0004, LongitudeDeg: places["a1"][1] + 0.0008,
		Motion: contract.MotionMoving, GroundspeedKts: 12, GroundTrackDeg: 235,
		ObservedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}}
	h.World(world)

	held, err := h.Press(ctx, "pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "hold position, traffic")
	assert.Contains(t, held.Transmission.Text, "expect pushback")
	state := groundState(t, h)
	require.NotNil(t, state.Pushback)
	assert.False(t, state.Pushback.Approved)

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Empty(t, expectedKey(menu), "held, the pilot waits to be called")

	still, err := h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, still.Transmission, "still blocked is not said again")

	h.World(atGate())
	cleared, err := h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "push back approved")
	pushbackElement(t, cleared.Transmission)
	assert.True(t, groundState(t, h).Pushback.Approved)
}

// A stand the aircraft faces out of has no push to give.
func TestNoPushIsGivenToAnAircraftThatTaxisOutForward(t *testing.T) {
	h := complexGround(t, judging("pushback_request", 0.95, nil))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "Ground, Test one two three, request pushback")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no pushback required, advise ready to taxi")
	assert.NotContains(t, result.Transmission.Text, " via ", "a request to move backwards is not answered with a route")
	assert.Nil(t, groundState(t, h).Pushback)
	assert.Nil(t, groundState(t, h).Taxi)
}

// The approval the pilot never heard holds nothing.
func TestAPushNobodyHeardIsWithdrawn(t *testing.T) {
	ctx := context.Background()
	h := complexGroundWorking(t, &contract.AbsentModel{}, "14")
	h.World(atGate())
	approved, err := h.Press(ctx, "pushback")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)

	_, err = h.Delivery(ctx, contract.DeliveryResult{TransmissionID: approved.Transmission.ID, Delivered: false, Reason: "not_heard"})
	require.NoError(t, err)
	assert.Nil(t, groundState(t, h).Pushback)
	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	assert.Equal(t, "pushback", expectedKey(menu), "and the pilot asks again")
}

var _ = scenario.New

func expectedKey(menu contract.Menu) string {
	item, found := menu.Expected()
	if !found {
		return ""
	}
	return item.Key
}

// Two pushes onto one junction, or a push into a taxi already routed through
// it, are one too many: the push's pavement is reserved like a taxi's, and
// the second waits.
func TestAPushIntoPavementAlreadyGivenAwayIsHeld(t *testing.T) {
	ctx := context.Background()
	zones := newAuthority()
	// Somebody else taxiing east along Alpha, through A1.
	for _, zone := range contract.ZonesAlong("FAA-COMPLEX", "other", "taxi", time.Now().Add(time.Hour),
		[]string{"FAA_COMPLEX_H07", "FAA_COMPLEX_A1", "FAA_COMPLEX_A2"}) {
		zones.give(zone)
	}
	h := complexGroundHolding(t, judging("pushback_request", 0.95, nil), zones)
	h.World(atGate())

	held, err := h.Pilot(ctx, "Ground, Test one two three, request pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "expect pushback")
	assert.Empty(t, zones.places("flight-1"), "a held push takes no pavement")

	require.NoError(t, zones.Release(ctx, "FAA-COMPLEX", "other"))
	approved, err := h.WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved")
	assert.NotEmpty(t, zones.places("flight-1"), "an approved push holds its pavement")
}
