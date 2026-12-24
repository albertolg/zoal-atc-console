package tower_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func givenToDepart(runway string) contract.CoordinationEvent {
	payload, _ := json.Marshal(map[string]string{
		"runway": runway, "callsign": "TEST123", "purpose": "departure", "destination": runway,
	})
	return contract.CoordinationEvent{
		Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower, Payload: payload,
	}
}

// clearedToDepart25 has Ground hand the aircraft over for departure from 25, and
// Tower clear it for takeoff when it says it is ready.
func clearedToDepart25(t *testing.T, h *scenario.Harness) {
	t.Helper()
	_, err := h.Coordination(context.Background(), givenToDepart("25"))
	require.NoError(t, err)
	cleared, err := h.World(at("holdshort25", true)).Pilot(context.Background(), "holding short two five, ready for departure")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	require.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
}

// At CYYZ the aircraft was crossed over 33R, reported across, was sent back to
// Ground, taxied to 33L, and was cleared for takeoff on it. Its readback,
// "cleared for takeoff, runway 33L", was answered "negative, cross runway three
// three right": the crossing it had finished minutes before was still on
// record, unread back, and a readback is checked against an open crossing
// first. A crossing is over when the aircraft is handed back, and a clearance
// onto a runway is not a crossing.
func TestAFinishedCrossingIsNotWhatATakeoffReadbackIsCheckedAgainst(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"runway": "14"}},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), lentToCross("14", "25"))
	require.NoError(t, err)
	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	require.Contains(t, crossed.Transmission.Text, "cross runway one four")

	across, err := h.Pilot(context.Background(), "crossed runway one four, test one two three")
	require.NoError(t, err)
	require.NotNil(t, across.Transmission)
	require.Contains(t, across.Transmission.Text, "contact Ground")
	assert.Nil(t, towerState(t, h).Crossing, "handed back, the crossing is over")

	clearedToDepart25(t, h)

	readBack, err := h.Pilot(context.Background(), "cleared for takeoff runway two five, test one two three")
	require.NoError(t, err)
	if readBack.Transmission != nil {
		assert.NotContains(t, readBack.Transmission.Text, "cross runway")
		assert.NotContains(t, readBack.Transmission.Text, "negative")
	}
}

// And the runway Departure is told the aircraft left is the one it took off
// from. The same stale crossing named 33R in Tower's handoff after a takeoff
// off 33L, and Departure turned the aircraft on DEDKI5's 33R vector leg,
// heading 340, where 33L publishes 345.
func TestTheHandoffToDepartureNamesTheRunwayTakenOffFrom(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "runway_vacated", Confidence: 0.94, Slots: map[string]string{"runway": "14"}},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h, _ := ottawa(t, model)

	_, err := h.Coordination(context.Background(), lentToCross("14", "25"))
	require.NoError(t, err)
	checksIn(t, h)
	_, err = h.Pilot(context.Background(), "crossed runway one four, test one two three")
	require.NoError(t, err)
	clearedToDepart25(t, h)

	airborne, err := h.World(at("fivemile25", false)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	handoff := coordinated(t, airborne.Coordination, "tower.handoff")
	var payload map[string]string
	require.NoError(t, json.Unmarshal(handoff.Payload, &payload))
	assert.Equal(t, "25", payload["runway"], "the runway it took off from, not the one it crossed")
}
