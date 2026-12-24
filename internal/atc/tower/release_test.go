package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// underTheCentre is a field whose Departure is worked from Winnipeg Center's
// channel, the way routing binds it where a field publishes no departure
// control, with an IFR departure on the board.
func underTheCentre(t *testing.T) *scenario.Harness {
	t.Helper()
	seat := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYOW" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "CYOW_CZWG_CTR_DEP", Facility: "CYOW", Name: "WINNIPEG", Role: contract.RoleDeparture,
				FrequencyHz: winnipegCenterChannel, CombinedWith: contract.RoleCenter},
		}, nil
	})
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: seat,
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
		Strips:  &oneStrip{strip: contract.Strip{Facility: "CYOW", Callsign: "TEST123", IFR: true, ClearanceID: "cx-1"}},
	})
	h.World(holdingAs("A320"))
	return h
}

// Out of Thunder Bay AC4418 was cleared for takeoff with nobody above knowing
// it was coming. An IFR departure from a field the centre works from above
// waits at the line for the centre's release (FAA JO 7110.65 4-3-4), and goes
// when it is given.
func TestAnIFRDepartureHoldsForTheCentresRelease(t *testing.T) {
	h := underTheCentre(t)
	held, err := h.Pilot(context.Background(), "tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, hold for release.", held.Transmission.Text)
	require.NotEmpty(t, held.Coordination)
	asked := held.Coordination[len(held.Coordination)-1]
	assert.Equal(t, "tower.release_request", asked.Kind)
	assert.Equal(t, contract.RoleDeparture, asked.To)
	assert.Equal(t, "CYOW_CZWG_CTR_DEP", asked.StationID)

	released, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.released", From: contract.RoleDeparture, To: contract.RoleTower,
		FromStation: "CYOW_CZWG_CTR_DEP",
		Payload:     []byte(`{"requestId":"` + towerState(t, h).Release.ID + `","runway":"25"}`),
	})
	require.NoError(t, err)
	require.NotNil(t, released.Transmission)
	assert.Contains(t, released.Transmission.Text, "cleared for takeoff")
}

// Asking again while the release is outstanding is not a second request.
func TestAskingAgainWhileHeldIsStillHoldForRelease(t *testing.T) {
	h := underTheCentre(t)
	_, err := h.Pilot(context.Background(), "tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	again, err := h.Advance(5*time.Second).Pilot(context.Background(), "test one two three, ready two five")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "hold for release")
	for _, effect := range again.Coordination {
		assert.NotEqual(t, "tower.release_request", effect.Kind)
	}
}

// A seat that does not answer does not strand the departure at the line:
// silence is not a refusal.
func TestAnUnansweredReleaseLetsTheDepartureGo(t *testing.T) {
	h := underTheCentre(t)
	_, err := h.Pilot(context.Background(), "tower, test one two three, holding short two five, ready")
	require.NoError(t, err)

	due, err := h.Advance(16*time.Second).TimerID(context.Background(), towerState(t, h).Release.ID, "tower.release_due")
	require.NoError(t, err)
	require.NotNil(t, due.Transmission)
	assert.Contains(t, due.Transmission.Text, "cleared for takeoff")
}
