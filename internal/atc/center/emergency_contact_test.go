package center_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft in distress sent to its field's approach is told "contact" with
// the element a cockpit tunes from, as every other handoff is, and the
// receiver is told who sent it and the level it was left at. Without the
// element an aircraft the console flies stayed on the centre's channel (#1436).
func TestACentreEmergencyHandoffCarriesTheContact(t *testing.T) {
	h := returning(t, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"problem": "engine failure", "airport": "CYOW"}})

	result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, request Ottawa")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	assert.False(t, result.Transmission.RequiresReadback, "emergency assistance owes no readback")
	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
	assert.Equal(t, []contract.Element{contract.Contact("CYOW_APP", 135150000)}, result.Transmission.Elements)

	sent := emergencyHandoff(t, result.Coordination)
	assert.Equal(t, "CZYZ_CTR", sent["fromStation"])
	assert.EqualValues(t, 34000, sent["altitudeFt"], "the strip's level")
	assert.Equal(t, "CYOW", sent["emergencyAirport"])
	assert.NotContains(t, sent, "sameChannel")
}

// Where the field's approach works the centre's own channel there is nothing
// to tune: no contact element, and the receiver is told it is the same channel.
func TestACentreEmergencyHandoffOnTheSameChannelCarriesNoContact(t *testing.T) {
	h := returningTo(t, centreChannel, judgementStub{Intent: "distress", Confidence: 0.98,
		Slots: map[string]string{"problem": "engine failure", "airport": "CYOW"}})

	result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, request Ottawa")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "contact")
	assert.Empty(t, result.Transmission.Elements)

	sent := emergencyHandoff(t, result.Coordination)
	assert.Equal(t, true, sent["sameChannel"])
	assert.Equal(t, "CZYZ_CTR", sent["fromStation"])
	assert.EqualValues(t, 34000, sent["altitudeFt"])
}

func emergencyHandoff(t *testing.T, coordination []contract.CoordinationEffect) map[string]any {
	t.Helper()
	require.Len(t, coordination, 1)
	assert.Equal(t, "CYOW_APP", coordination[0].StationID)
	var sent map[string]any
	require.NoError(t, json.Unmarshal(coordination[0].Payload, &sent))
	return sent
}
