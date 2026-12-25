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
// checks in still climbing through the top of the terminal area. It must not be
// sent back to the controller that just handed it over.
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

// Without a handoff, an aircraft calling from inside the terminal area has the
// wrong controller and is told the right one.
func TestAnAircraftNobodyHandedUpIsStillSentToTheTerminal(t *testing.T) {
	h := working(t, judging("check_in", 0.95, map[string]string{"altitude_ft": "9000"}))
	h.World(flying(-74, 9000, 90))

	result, err := h.Pilot(context.Background(), "montreal center, test one two three, niner thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
}

// An aircraft handed up while still inside the terminal area is this centre's,
// and so is the level above it. The owner of the requested level is compared
// with the position being asked, not with the owner of the airspace the
// aircraft is in.
func TestALevelInThisCentresOwnSkyIsGivenWhileStillInTheTerminalArea(t *testing.T) {
	h := handedUpAskingFor370(t)

	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three seven zero.", result.Transmission.Text)
}

// A level in another centre's airspace is still theirs to give, whatever
// airspace the aircraft is in.
func TestALevelInAnotherCentresSkyIsStillRefused(t *testing.T) {
	h := handedUpAskingFor370(t)

	// This is Toronto's position, asked about a level that is Montreal's.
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

// An aircraft handed back after being handed on is this position's again, so
// its check-in is not answered with the old handoff.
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
