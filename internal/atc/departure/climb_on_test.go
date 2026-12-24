package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// P56: out of Punta Cana, ACA252 was cleared to eleven thousand with FL380
// filed, told "climb to one one thousand" on check-in, and nothing else for six
// and a half minutes inside a terminal area that goes to 15,500. It left that
// area sideways into another airport's and was handed to that approach rather
// than to the centre.

// climbingOut is an aircraft cleared to seven thousand with FL380 filed,
// identified, told seven thousand, and having read it back.
func climbingOut(t *testing.T, readback string) *scenario.Harness {
	t.Helper()
	board := cleared("4776", 7000)
	board.strip.CruiseAltitudeFt = 38000
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "7000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "7000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "12000"}},
		}},
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(squawking(out(4, 45, 2500), 4776))
	checkIn, err := h.Pilot(context.Background(), "departure, two thousand climbing seven thousand")
	require.NoError(t, err)
	require.NotNil(t, checkIn.Transmission)
	require.Contains(t, checkIn.Transmission.Text, "climb and maintain seven thousand")
	if readback != "" {
		_, err = h.Pilot(context.Background(), readback)
		require.NoError(t, err)
		require.True(t, departureState(t, h).Climb.ReadBack)
	}
	return h
}

// Reaching seven thousand with the terminal area going to 12,500 and FL380 to
// go: climbed to the top of it, with who gives the rest, and handed to the
// centre once it gets there.
func TestAnAircraftReachingItsLevelIsClimbedToTheTopOfThisAirspace(t *testing.T) {
	h := climbingOut(t, "climb and maintain seven thousand, test one two three")

	h.World(squawking(out(10, 45, 6500), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission, "the aircraft was left at seven thousand with FL380 to go")
	assert.Contains(t, result.Transmission.Text, "climb and maintain one two thousand")
	assert.Contains(t, result.Transmission.Text, "expect higher from Montreal")
	assert.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
	assert.Empty(t, departureState(t, h).HandedTo)

	_, err = h.Pilot(context.Background(), "climb and maintain one two thousand, test one two three")
	require.NoError(t, err)
	h.World(squawking(out(16, 45, 12000), 4776))
	top, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, top.Transmission, "nobody handed the aircraft on at the top")
	assert.Contains(t, top.Transmission.Text, "contact Montreal")
}

// Still well below it, the climb it has is the one it is flying.
func TestAnAircraftStillClimbingToItsLevelIsNotClimbedFurther(t *testing.T) {
	h := climbingOut(t, "climb and maintain seven thousand, test one two three")

	h.World(squawking(out(8, 45, 5000), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "climb and maintain")
	}
	assert.Equal(t, 7000, departureState(t, h).Climb.AltitudeFt)
}

// A level the pilot has not read back is not built on: the readback comes
// first, and the next climb after it.
func TestAnUnreadLevelIsNotClimbedFurther(t *testing.T) {
	h := climbingOut(t, "")

	h.World(squawking(out(10, 45, 6500), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "one two thousand")
	}
	assert.Equal(t, 7000, departureState(t, h).Climb.AltitudeFt)
}

// Going no higher than it has: nothing to give.
func TestAnAircraftAtItsCruiseIsNotClimbed(t *testing.T) {
	board := cleared("4776", 7000)
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "7000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "7000"}},
		}},
		Airports: airports(), Airspace: terminal(), Strips: board,
	})
	h.World(squawking(out(4, 45, 2500), 4776))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing seven thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "climb and maintain seven thousand, test one two three")
	require.NoError(t, err)

	h.World(squawking(out(10, 45, 7000), 4776))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "climb and maintain")
	}
}
