package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft above the level this position assigned it.

func TestAnAircraftAboveItsAssignedLevelIsAskedAboutIt(t *testing.T) {
	h := identified(t)

	result, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.Equal(t, "TEST123, verify assigned altitude five thousand, showing niner thousand.",
		result.Transmission.Text)
	assert.Equal(t, 5000, departureState(t, h).QueriedAboveFt)
}

// It asks and never instructs, because this position does not know why the
// aircraft is where it is: it may hold a higher clearance from somebody else.
func TestTheQueryDoesNotIssueAnAltitude(t *testing.T) {
	h := identified(t)

	result, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "climb")
	assert.NotContains(t, result.Transmission.Text, "descend")
	assert.NotContains(t, result.Transmission.Text, "maintain five thousand")
	assert.Nil(t, departureState(t, h).Climb, "and nothing is assigned by asking")
}

// Once per assigned level.
func TestTheSameLevelIsOnlyAskedAboutOnce(t *testing.T) {
	h := identified(t)

	first, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	again, err := h.World(out(11, 45, 9500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "asked, and not asked again")
}

// A new assignment is a new question.
func TestANewAssignmentCanBeAskedAboutAgain(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})

	asked, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	require.Equal(t, 5000, departureState(t, h).QueriedAboveFt)

	// Now cleared to eight thousand, and above that too.
	_, err = h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))

	result, err := h.World(out(11, 45, 12000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify assigned altitude eight thousand")
	assert.Equal(t, 8000, departureState(t, h).QueriedAboveFt)
}

// Below its assigned level is what a departure looks like for most of the time
// this position is working it.
func TestAnAircraftClimbingToItsLevelIsNotAskedAnything(t *testing.T) {
	h := identified(t)

	for _, altitude := range []float64{2500, 3000, 4000, 4900} {
		result, err := h.World(out(6, 45, altitude)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission, "climbing through %.0f", altitude)
	}
}

// The console sees an altitude and never a vertical rate, so one sample above
// the assignment could be a level-off overshoot. The margin is set past where
// an overshoot settles.
func TestAnOvershootInsideTheMarginIsNotAskedAbout(t *testing.T) {
	h := identified(t)

	result, err := h.World(out(10, 45, 5600)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "six hundred feet high is a level-off, not a bust")
}

// Above both its level and the terminal area, the aircraft is on its way out:
// the handoff answers it and the level is not asked about.
func TestAnAircraftAboveBothItsLevelAndTheAirspaceIsHandedOnInstead(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "12000"},
	})
	_, err := h.Pilot(context.Background(), "request one two thousand")
	require.NoError(t, err)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)

	result, err := h.World(out(20, 66, 16160.773)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
	assert.NotContains(t, result.Transmission.Text, "verify assigned altitude")
	assert.Zero(t, departureState(t, h).QueriedAboveFt, "and nothing was asked about the level")
}

// Still inside this airspace and above the level this position gave, the
// aircraft is asked about it. The readout is said to the nearest hundred feet.
func TestAnAircraftHighInsideThisAirspaceIsAskedAboutIt(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NoError(t, h.Played(context.Background()))

	result, err := h.World(out(10, 45, 11160.773)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, verify assigned altitude eight thousand, showing one one thousand two hundred.",
		result.Transmission.Text)
}

// An aircraft nobody has identified is not one this position is working yet.
func TestAnUnidentifiedAircraftIsNotAskedAboutItsLevel(t *testing.T) {
	h := ottawa(t, judging("unknown", 0.9, nil))

	result, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_has_not_identified_this_aircraft", result.NoActionReason)
}

// Handed on and still on the frequency, the aircraft is the next controller's.
func TestAnAircraftAlreadyHandedOnIsNotAskedAboutItsLevel(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "5000"},
	})
	_, err := h.Pilot(context.Background(), "request five thousand")
	require.NoError(t, err)
	handed, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Montreal Center")

	result, err := h.World(out(10, 45, 6500)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_aircraft_handed_on", result.NoActionReason)
}

// Handed on, a readback of the new channel the frequency matcher cannot read is
// not answered.
func TestAGarbledReadbackAfterTheHandoffIsNotAnswered(t *testing.T) {
	h := identified(t, judgementStub{Intent: "readback", Confidence: 0.9})
	handed, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Montreal Center")

	result, err := h.Pilot(context.Background(), "1 3 2.8 5, 8 8 test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "departure_handed_on", result.NoActionReason)
}

// Handed on and still asking this position for a level, the pilot hears where
// to go again.
func TestARequestAfterTheHandoffHearsTheHandoffAgain(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "33000"},
	})
	handed, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Montreal Center")

	result, err := h.Pilot(context.Background(), "request flight level three three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, handed.Transmission.Text, result.Transmission.Text)
	assert.NotContains(t, result.Transmission.Text, "unable")
}

// "New flight" is a different journey under the same flight ID, which comes
// from the plugin installation, so nothing of the last one is kept.
func TestANewFlightForgetsTheLastOnesHandoff(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95})
	handed, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, handed.Transmission.Text, "contact Montreal Center")

	ended, err := h.WorldChanged(context.Background(), contract.WorldSessionEnded, "pilot_ended")
	require.NoError(t, err)
	assert.Nil(t, ended.Transmission)
	assert.Equal(t, "departure_flight_session_ended", ended.NoActionReason)
	assert.Empty(t, departureState(t, h).HandedTo)

	result, err := h.World(out(1, 45, 1400)).Pilot(context.Background(), "Ottawa departure, AC21 with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "contact Montreal")
	assert.NotContains(t, result.Transmission.Text, "contact Toronto")
	assert.Contains(t, result.Transmission.Text, "radar contact")
}

// A level the pilot has not heard yet is not one they have gone past.
func TestALevelNotYetHeardIsNotAskedAbout(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	_, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)

	unheard, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if unheard.Transmission != nil {
		assert.NotContains(t, unheard.Transmission.Text, "verify assigned altitude")
	}

	require.NoError(t, h.Played(context.Background()))
	heard, err := h.World(out(10, 45, 9000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, heard.Transmission)
	assert.Contains(t, heard.Transmission.Text, "verify assigned altitude eight thousand")
}
