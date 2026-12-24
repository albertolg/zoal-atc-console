package oceanic_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestAnOceanicMaydayIsAnswered(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "distress", Confidence: 0.96},
		{Intent: "unknown", Confidence: 0.9},
	}}
	h := working(t, model)
	result, err := h.Pilot(context.Background(), "gander, mayday mayday, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say nature of emergency and intentions.", result.Transmission.Text)

	later, err := h.Pilot(context.Background(), "standby for the nature")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Equal(t, "TEST123, roger, say intentions.", later.Transmission.Text)
}

// The next area is told of the emergency with the aircraft, so it has priority
// there without the pilot declaring it again (O2).
func TestAnEmergencyCrossesIntoTheNextAreaWithTheAircraft(t *testing.T) {
	for _, tc := range []struct{ intent, want string }{
		{"distress", "distress"},
		{"urgency", "urgency"},
	} {
		t.Run(tc.intent, func(t *testing.T) {
			h := working(t, judging(tc.intent, 0.96, map[string]string{"problem": "engine failure"}))
			_, err := h.Pilot(context.Background(), "gander, engine failure, test one two three")
			require.NoError(t, err)

			result, err := h.World(overWater(-20, 35000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.Len(t, result.Coordination, 1)
			assert.Equal(t, "oceanic.handoff", result.Coordination[0].Kind)
			var sent map[string]any
			require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &sent))
			assert.Equal(t, tc.want, sent["emergency"])
			assert.Equal(t, "engine failure", sent["problem"])
		})
	}
}

// A mayday made to the centre is still one when the aircraft is over the
// ocean: the pilot is not asked to declare it again.
func TestAnEmergencyHandedToOceanicIsKept(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleOceanic,
		Payload: []byte(`{"callsign":"TEST123","emergency":"distress","problem":"engine failure"}`),
	})
	require.NoError(t, err)
	held := oceanicState(t, h).Emergency
	require.NotNil(t, held)
	assert.True(t, held.Distress)
	assert.Equal(t, "engine failure", held.Problem)

	later, err := h.Pilot(context.Background(), "gander, test one two three, with you")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Equal(t, "TEST123, roger, say intentions.", later.Transmission.Text)
}

// An ordinary handoff brings no emergency with it.
func TestAnOrdinaryHandoffDeclaresNoEmergency(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleOceanic,
		Payload: []byte(`{"callsign":"TEST123","altitudeFt":35000}`),
	})
	require.NoError(t, err)
	assert.Nil(t, oceanicState(t, h).Emergency)
}

// A mayday is one emergency, and a later word is not a second one: distress is
// not downgraded by a pan-pan said afterwards, and what was wrong with the
// aircraft is not forgotten because the pilot said something else next.
func TestALaterWordDoesNotDowngradeAMayday(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure"}},
		{Intent: "urgency", Confidence: 0.9, Slots: map[string]string{}},
	}}
	h := working(t, model)
	_, err := h.Pilot(context.Background(), "gander, mayday, engine failure")
	require.NoError(t, err)

	later, err := h.Pilot(context.Background(), "gander, pan pan")
	require.NoError(t, err)
	require.NotNil(t, later.Transmission)
	assert.Equal(t, "TEST123, roger mayday, say intentions.", later.Transmission.Text)

	held := oceanicState(t, h).Emergency
	require.NotNil(t, held)
	assert.True(t, held.Distress, "a pan pan said after a mayday is still a mayday")
	assert.Equal(t, "engine failure", held.Problem)
}

// Where the pilot says they are going is what the mayday wants, so nothing is
// asked after it (C101).
func TestAMaydayThatSaysWhereItIsGoingIsNotAskedAgain(t *testing.T) {
	h := working(t, judging("distress", 0.96,
		map[string]string{"problem": "engine failure", "airport": "CYQX"}))

	result, err := h.Pilot(context.Background(), "gander, mayday, engine failure, requesting direct CYQX")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger mayday.", result.Transmission.Text)
	assert.Equal(t, "engine failure", oceanicState(t, h).Emergency.Problem)
}

// An emergency code is an emergency whether or not anything was said
// (FAA JO 7110.65 10-2-5e), and the minimum is who, the nature of the
// emergency and the pilot's desires. The aircraft is known, so the rest is
// asked for — once.
func TestASquawkThisPositionHasNotHeardOfIsAskedAbout(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	h.Receiving(scenario.ReceiverSilent)
	squawking := overShanwick()
	squawking.Ownship.SquawkCode = 7700

	asked, err := h.World(squawking).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, asked.Transmission.Category)
	assert.Contains(t, asked.Transmission.Text, "squawking emergency")
	assert.False(t, asked.Transmission.RequiresReadback)

	held := oceanicState(t, h).Emergency
	require.NotNil(t, held)
	assert.True(t, held.Distress)
	assert.True(t, held.Squawk, "and it is known to have come from the transponder")

	// Asked once. The aircraft still leaves the area, and is not asked about
	// the same emergency a second time.
	again, err := h.World(squawking).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "nothing is said twice about an emergency already asked about")
	require.Len(t, again.Coordination, 1, "and the aircraft goes on its way")
	assert.Equal(t, contract.CoordinationHandoffOffer, again.Coordination[0].Kind)
}

// A code that is not an emergency code is nothing to ask about.
func TestAnOrdinarySquawkIsNotAnEmergency(t *testing.T) {
	h := working(t, judging("unknown", 0.9, nil))
	h.Receiving(scenario.ReceiverSilent)
	cruising := overShanwick()
	cruising.Ownship.SquawkCode = 2341

	result, err := h.World(cruising).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Nil(t, oceanicState(t, h).Emergency)
}
