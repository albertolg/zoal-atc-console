package departure_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Handed on silently, the pilot does not know the controller changed, and
// reads back to whoever said it. Out of Thunder Bay "proceed direct LESIS"
// went out and the aircraft was handed to the centre in the same breath; the
// readback reached Winnipeg Center, which answered "say again" four times. An
// instruction still waiting for its readback holds a same-channel handoff.
func TestASilentHandoffWaitsForTheReadbackOfWhatWasJustSaid(t *testing.T) {
	const montreal contract.FrequencyHz = 132_850_000
	h := identified(t, judgementStub{Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"}})
	h.Station(contract.StationView{
		ID: "CYOW_CZUL_CTR_DEP", Facility: "CYOW", Name: "MONTREAL",
		Role: contract.RoleDeparture, FrequencyHz: montreal, CombinedWith: contract.RoleCenter,
	}).Tune(montreal)
	climbed, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, climbed.Transmission)
	require.NotNil(t, departureState(t, h).Climb)
	require.False(t, departureState(t, h).Climb.ReadBack, "the climb just given is still unread")

	held, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Empty(t, held.Coordination, "not handed on with its own climb unread")
	assert.Empty(t, departureState(t, h).HandedTo)
}

// At a field with no departure control the field's Departure is worked from
// the centre's channel, by the centre's controller. Leaving the field's sky,
// the aircraft goes to that same controller, and nobody tells the pilot to
// call the frequency they are already on.
func TestADepartureSeatOnTheCentresChannelHandsOverSilently(t *testing.T) {
	const montreal contract.FrequencyHz = 132_850_000
	h := identified(t)
	h.Station(contract.StationView{
		ID: "CYOW_CZUL_CTR_DEP", Facility: "CYOW", Name: "MONTREAL",
		Role: contract.RoleDeparture, FrequencyHz: montreal, CombinedWith: contract.RoleCenter,
	}).Tune(montreal)

	result, err := h.World(out(20, 45, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission, "the same controller on the same channel")
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)
	var payload struct {
		SameChannel bool `json:"sameChannel"`
	}
	require.NoError(t, json.Unmarshal(result.Coordination[0].Payload, &payload))
	assert.True(t, payload.SameChannel, "the centre takes it identified")
	assert.Equal(t, string(contract.RoleCenter), departureState(t, h).HandedTo)
}
