package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
)

// P52: radio communications are transferred before an aircraft enters the
// receiving controller's airspace (FAA JO 7110.65 2-1-17a, 5-4-5a). Departure
// used to wait until the aircraft was outside, and an aircraft that is
// outside is already the centre's on every observation that follows.

// Twenty-two miles out on a terminal area twenty-five miles wide, at 210 knots:
// a minute from the edge, and handed on now.
func TestAnAircraftAboutToLeaveSidewaysIsHandedOnBeforeTheBoundary(t *testing.T) {
	h := identified(t)
	h.World(out(22, 45, 5000))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "nobody handed the aircraft on ahead of the boundary")
	assert.Contains(t, result.Transmission.Text, "contact Montreal")
	assert.Equal(t, "center", departureState(t, h).HandedTo)
}

// Fifteen miles out is two minutes and more from it, and stays.
func TestAnAircraftWellInsideIsNotHandedOnEarly(t *testing.T) {
	h := identified(t)
	h.World(out(15, 45, 5000))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, departureState(t, h).HandedTo)
}

// Ahead in height too. Cleared to sixteen thousand by Delivery, which this
// position does not take away (P47), and passing eleven thousand five hundred
// toward it: a minute from now it is above the terminal area's 12,500 feet.
func TestAnAircraftAboutToClimbOutOfTheTopIsHandedOnBeforeIt(t *testing.T) {
	board := cleared("4776", 16000)
	board.strip.CruiseAltitudeFt = 38000
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"passing_altitude_ft": "2000"}),
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(squawking(out(4, 45, 2500), 4776))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing one six thousand")
	require.NoError(t, err)
	require.Nil(t, departureState(t, h).Climb, "the held level is kept, not replaced")

	h.World(squawking(out(8, 45, 9000), 4776))
	early, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if early.Transmission != nil {
		assert.NotContains(t, early.Transmission.Text, "contact", "a minute on it is still inside")
	}

	h.World(squawking(out(8, 45, 11500), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "nobody handed the aircraft on ahead of the ceiling")
	assert.Contains(t, result.Transmission.Text, "contact Montreal")
}

// With no strip on the board, the level the pilot asked for says where the
// flight is going. Asked for FL350, given twelve thousand, and levelled there:
// handed on at the top rather than kept for want of a strip.
func TestThePilotsOwnRequestHandsOnAtTheTopWithNoStrip(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "35000"},
	})
	h.World(out(10, 45, 7000))
	asked, err := h.Pilot(context.Background(), "request flight level three five zero")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)

	h.World(out(14, 45, 12000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "nobody handed the aircraft on at the top")
	assert.Contains(t, result.Transmission.Text, "contact Montreal")
}

// And the filed plan says it when the pilot has not asked.
func TestTheFiledCruiseHandsOnAtTheTopWithNoStrip(t *testing.T) {
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "12000"}},
		}},
		Airports: airports(), Airspace: terminal(),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return contract.FlightPlan{Origin: "CYOW", CruiseAltitudeFt: 33000}, true, nil
		}),
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing one two thousand")
	require.NoError(t, err)

	h.World(out(14, 45, 12000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "nobody handed the aircraft on at the top")
	assert.Contains(t, result.Transmission.Text, "contact Montreal")
}
