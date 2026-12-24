package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A mayday on final to a runway another aircraft holds is told to continue,
// and the position asks the aircraft holding it to make room: it tells itself,
// about that flight (#1321, FAA JO 7110.65 2-1-4).
func TestAMaydayRefusedTheRunwayAsksTheHolderToMakeRoom(t *testing.T) {
	h, runways := ottawa(t, &speaking{turns: []judgementStub{{
		Intent: "distress", Confidence: 0.97,
		Slots: map[string]string{"problem": "engine fire", "runway": "25", "position": "final"},
	}}})
	runways.givenTo("ai:departure", "07/25", "departure")

	result, err := h.World(at("fivemile25", false)).
		Pilot(context.Background(), "mayday mayday mayday, test one two three, engine fire, five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "TEST123, roger mayday, ")
	assert.Contains(t, result.Transmission.Text, "continue")

	asked := coordinated(t, result.Coordination, "tower.emergency_traffic")
	assert.Equal(t, contract.RoleTower, asked.To, "a position may only tell itself about another aircraft")
	assert.Equal(t, "ai:departure", asked.FlightID)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(asked.Payload, &payload))
	assert.Equal(t, "07/25", payload["runway"])
	assert.Equal(t, "TEST123", payload["callsign"])
}

// Priority is distress's (2-1-4). A pan-pan is told to continue like anybody.
func TestAPanPanDoesNotMoveAnybody(t *testing.T) {
	h, runways := ottawa(t, &speaking{turns: []judgementStub{{
		Intent: "urgency", Confidence: 0.95,
		Slots: map[string]string{"problem": "sick passenger", "runway": "25", "position": "final"},
	}}})
	runways.givenTo("ai:departure", "07/25", "departure")

	result, err := h.World(at("fivemile25", false)).
		Pilot(context.Background(), "pan pan, test one two three, sick passenger, five mile final two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "roger pan pan")
	assert.Empty(t, result.Coordination)
}

func emergencyTraffic() contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{"runway": "07/25", "callsign": "ACA21"})
	return contract.CoordinationEvent{
		Kind: "tower.emergency_traffic", From: contract.RoleTower, To: contract.RoleTower, Payload: payload,
	}
}

// A departure lined up and waiting leaves the runway, and gives it and its
// place on it back.
func TestALinedUpDepartureLeavesTheRunwayForAMayday(t *testing.T) {
	h, ctx := linedUp(t)
	result, err := h.World(at("onrunway", true)).Coordination(ctx, emergencyTraffic())
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, exit runway two five, emergency traffic on final.", result.Transmission.Text)
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category)
	assert.Nil(t, towerState(t, h).Clearance, "the line-up clearance is withdrawn")
}

// A departure cleared for takeoff and still at the hold line has the clearance
// cancelled and stays where it is, and the runway goes back.
func TestACancelledTakeoffHoldsPosition(t *testing.T) {
	h, runways, _ := clearedForTakeoff(t)
	_, held := runways.held("CYOW", "07/25")
	require.True(t, held)

	result, err := h.World(at("holdshort25", true)).Coordination(context.Background(), emergencyTraffic())
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, cancel takeoff clearance, hold position, emergency traffic on final.",
		result.Transmission.Text)
	_, held = runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is free for the emergency")
	assert.Nil(t, towerState(t, h).Clearance)
}

// A departure already on its takeoff roll goes: stopping it at speed is the
// greater danger.
func TestADepartureOnItsRollIsLeftToGo(t *testing.T) {
	h, runways, _ := clearedForTakeoff(t)
	rolling := at("onrunway", true)
	rolling.Ownship.GroundspeedKts = 90

	result, err := h.World(rolling).Coordination(context.Background(), emergencyTraffic())
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_emergency_traffic_departure_rolling", result.NoActionReason)
	_, held := runways.held("CYOW", "07/25")
	assert.True(t, held)
}

// An arrival ahead lands: it is off the runway sooner than it could be sent
// around.
func TestAnArrivalAheadKeepsItsClearance(t *testing.T) {
	h, _, _ := clearedToLand(t)
	result, err := h.World(at("shortfinal25", false)).Coordination(context.Background(), emergencyTraffic())
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.NotNil(t, towerState(t, h).Clearance)
}

// The pilot reading the cancellation back is checked against it, not told
// "say again" for having no clearance left to read back.
func TestTheCancellationIsReadBack(t *testing.T) {
	h, _, _ := clearedForTakeoffSaying(t, readbackVerdict{Verdict: "correct", Confidence: 0.95},
		judgementStub{Intent: "readback", Confidence: 0.95})
	_, err := h.World(at("holdshort25", true)).Coordination(context.Background(), emergencyTraffic())
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "cancel takeoff clearance, holding position, test one two three")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "tower_gave_way_read_back", result.NoActionReason)
	require.NotNil(t, towerState(t, h).GaveWay)
	assert.True(t, towerState(t, h).GaveWay.ReadBack)
}
