package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
)

// The gates in front of a transmission, before anything is judged.

// A pilot on another frequency is talking to somebody else. This position does
// not answer them, and does not count the turn either.
func TestATransmissionOnAnotherFrequencyIsNotAnswered(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))
	_, err := h.Pilot(context.Background(), "gander, how do you read")
	require.NoError(t, err)
	require.Equal(t, uint64(1), oceanicState(t, h).PilotTurns)

	h.Tune(shanwick)
	result, err := h.Pilot(context.Background(), "gander, how do you read")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "aircraft_not_on_oceanic_frequency", result.NoActionReason)
	assert.Equal(t, uint64(1), oceanicState(t, h).PilotTurns,
		"a transmission to somebody else is not one of this position's turns")
}

// The readback of a frequency change is not a call. A replay of a real flight
// answered "118.35 AC21" with "stand by" and "128.8 AC21" with "go ahead",
// holding a pilot on a frequency they had just been told to leave.
func TestAReadbackOfTheNewFrequencyIsNotACall(t *testing.T) {
	h := working(t, judging("radio_check", 0.94, nil))
	_, err := h.World(overShanwick()).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Equal(t, string(contract.RoleOceanic), oceanicState(t, h).HandedTo)

	result, err := h.Pilot(context.Background(), "roger, changing over to one two eight point one zero")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "oceanic_handoff_read_back", result.NoActionReason)
}

// A pilot asking to land somewhere other than where they are going, while
// already in an emergency: what they are told is the emergency's, because
// nobody in distress is stood by while this position reasons about what they
// meant.
func TestALandingRequestFromAnAircraftInAnEmergencyIsTheEmergency(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
		{Intent: "landing_request", Confidence: 0.93, Slots: map[string]string{"airport": "CYQX"}},
	}}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "gander, mayday, engine failure")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "we'd like to return to gander runway zero nine")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.Equal(t, "TEST123, roger mayday.", result.Transmission.Text)
}

// A pilot asking for a level.

// A level request with no level in it is asked for the level. Nothing is
// invented: this position issues one the pilot asked for and never one of its
// own choosing.
func TestALevelRequestWithNoLevelInItAsksForTheLevel(t *testing.T) {
	h := working(t, judging("level_request", 0.94, nil))

	result, err := h.Pilot(context.Background(), "gander, we'd prefer a different level")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, say requested level.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Nil(t, oceanicState(t, h).Assigned)
}

// Asking again for the level already held repeats it rather than issuing a new
// one: a second transmission of the same instruction is not a second level,
// and the readback still owed is the same readback.
func TestAskingForTheLevelAlreadyHeldRepeatsIt(t *testing.T) {
	h := working(t, judging("level_request", 0.94, map[string]string{"altitude_ft": "37000"}))
	first, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	issued := oceanicState(t, h).Assigned
	require.NotNil(t, issued)

	again, err := h.Pilot(context.Background(), "still request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Equal(t, first.Transmission.Text, again.Transmission.Text)

	held := oceanicState(t, h)
	require.NotNil(t, held.Assigned)
	assert.Equal(t, issued.ID, held.Assigned.ID, "the level standing is the one repeated")
	assert.False(t, held.Assigned.ReadBack, "and it is still owed its readback")
}

// The published area decides a level the same way it decides one for a centre:
// a level in somebody else's airspace is theirs to give. Gander Oceanic works
// the atlantic above three five zero, and Moncton Center the sky under it.
func TestALevelInAnotherAreasAirspaceIsNotGiven(t *testing.T) {
	moncton := contract.StationView{ID: "CCGN_CTR", Facility: "CCGN", Name: "Moncton Center",
		Role: contract.RoleCenter, FrequencyHz: 128_100_000}
	ganderArea := contract.StationView{ID: "CZQX_OCEANIC", Facility: "CZQX", Name: "Gander Oceanic",
		Role: contract.RoleOceanic, FrequencyHz: gander}
	h, err := scenarioFor(oceanic.Dependencies{
		Model: judging("level_request", 0.94, map[string]string{"altitude_ft": "29000"}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, _, _ float64, altitude float64) (contract.StationView, bool, error) {
			if altitude >= 35000 {
				return ganderArea, true, nil
			}
			return moncton, true, nil
		}),
	})
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level two niner zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable, expect it from Moncton Center.", result.Transmission.Text)
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Nil(t, oceanicState(t, h).Assigned, "a level nobody here gives is not issued")
}

// A pilot asking to land somewhere other than where they are going, with no
// emergency behind it. Oceanic holds no runway, no approach and no field, so
// there is nothing here to authorize: it is stood by and asked what they want,
// which is the same answer as any other transmission this position cannot place.
func TestALandingRequestWithNoEmergencyIsNotAuthorized(t *testing.T) {
	h := working(t, judging("landing_request", 0.92, map[string]string{"airport": "CYHZ"}))

	result, err := h.Pilot(context.Background(), "we would like to divert to Gander")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "CYHZ",
		"a field this position knows nothing about is not confirmed back")
	assert.Equal(t, contract.CategoryAdvisory, result.Transmission.Category)
	assert.Nil(t, oceanicState(t, h).Assigned)
}
