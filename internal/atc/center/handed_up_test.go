package center_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func departureHandedUp() contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "altitudeFt": 12000})
	return contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter, Payload: payload,
	}
}

// A departure is transferred before the boundary (FAA JO 7110.65 5-4-5), so it
// checks in still climbing through the top of the terminal area. Out of Ottawa
// at 11,700 feet, "Montreal Centre, AC21 with you" was answered "contact
// Ottawa/Gatineau Approach" — the aircraft sent back to the controller that had
// just handed it over.
func TestAnAircraftTheTerminalHandedUpIsNotSentBack(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "11700"}))
	_, err := h.Coordination(context.Background(), departureHandedUp())
	require.NoError(t, err)

	h.World(flying(-74, 9000, 90))
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, climbing through one one thousand seven hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "contact Ottawa Terminal")
	assert.Contains(t, result.Transmission.Text, "radar contact")
}

// Without the handoff, an aircraft calling from inside the terminal area has
// the wrong controller, and is told the right one.
func TestAnAircraftNobodyHandedUpIsStillSentToTheTerminal(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "9000"}))
	h.World(flying(-74, 9000, 90))

	result, err := h.Pilot(context.Background(), "montreal center, test one two three, niner thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
}

// Handed up still inside the terminal area, the aircraft is this centre's and so
// is the level above it. Out of Toronto at twelve thousand feet, DAL114 asked
// Toronto Centre for flight level 400 and was told "unable, expect it from
// Toronto Center": the sky it was in was the terminal's, the sky it asked for
// was Toronto's own, and the two were compared with each other rather than with
// the position being asked.
func TestALevelInThisCentresOwnSkyIsGivenWhileStillInTheTerminalArea(t *testing.T) {
	h := handedUpAskingFor370(t)

	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three seven zero.", result.Transmission.Text)
}

// A level in another centre's sky is still theirs, whatever the aircraft is in.
func TestALevelInAnotherCentresSkyIsStillRefused(t *testing.T) {
	h := handedUpAskingFor370(t)

	// Toronto's position, asked about a level that is Montreal's.
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000})
	h.Tune(133400000)
	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "unable")
}

// handedUpAskingFor370 is a departure handed up to Montreal Center at 11,700
// feet, checked in, and about to ask for flight level 370.
func handedUpAskingFor370(t *testing.T) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "11700"}},
		{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
	}}
	h := working(t, model)
	_, err := h.Coordination(context.Background(), departureHandedUp())
	require.NoError(t, err)
	h.World(flying(-74, 11700, 90))
	_, err = h.Pilot(context.Background(), "montreal center, test one two three, one one thousand seven hundred")
	require.NoError(t, err)
	return h
}

// Handed back after handing the aircraft on, Center works it again. Off
// Vancouver, Center sent ACA252 to Boundary Bay Departure, Victoria Approach
// handed it back to Center, and the pilot's check-in was answered with the old
// "contact Boundary Bay Departure" repeated.
func TestAnAircraftHandedBackIsNotSentToWhereItWasHandedBefore(t *testing.T) {
	h := identified(t, judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "9000"}})
	handed, err := h.World(flying(-74, 9000, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact")

	h.Advance(3 * time.Minute)
	payload, _ := json.Marshal(map[string]any{"callsign": "TEST123", "altitudeFt": 13000})
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "approach.handoff", From: contract.RoleApproach, To: contract.RoleCenter, Payload: payload,
	})
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "montreal center, test one two three, niner thousand")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotEqual(t, handed.Transmission.Text, result.Transmission.Text)
	}
}
