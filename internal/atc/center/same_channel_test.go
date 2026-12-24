package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Where routing binds the field's Approach to this centre's own channel, the
// centre is the approach controller: the arrival goes to that seat, which
// vectors it and clears the approach, and the pilot is not told to call the
// frequency they are already on.
func TestAnArrivalGoesToTheCentresOwnApproachSeatSilently(t *testing.T) {
	seat := contract.StationsFunc(func(_ context.Context, airportID string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYHM_TWR", Facility: "CYHM", Name: "HAMILTON", Role: contract.RoleTower, FrequencyHz: 125000000},
			{ID: "CYHM_CZYZ_CTR_APP", Facility: "CYHM", Name: "TORONTO", Role: contract.RoleApproach,
				FrequencyHz: centreChannel, CombinedWith: contract.RoleCenter},
		}, nil
	})
	h := arrivingWith(t, filedTo("DCT ILUSI TICAT1"), near(100, 34000), seat)
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.Advance(flown).World(near(40, 16000))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_arrival_to_its_own_approach_seat", result.NoActionReason)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, "CYHM_CZYZ_CTR_APP", result.Coordination[0].StationID)
	assert.Contains(t, string(result.Coordination[0].Payload), `"sameChannel":true`)
	assert.Equal(t, "approach", centerState(t, h).HandedTo)
}

// The other way: a departure handed up from the centre's own Departure seat
// is the same controller's aircraft, already identified off the runway.
func TestADepartureFromTheCentresOwnSeatIsIdentified(t *testing.T) {
	h := arrivingWith(t, filedTo("DCT ILUSI TICAT1"), near(40, 9000), published())
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleCenter,
		FromStation: "CYHM_CZYZ_CTR_DEP",
		Payload:     []byte(`{"callsign":"TEST123","altitudeFt":9000,"sameChannel":true}`),
	})
	require.NoError(t, err)
	assert.True(t, centerState(t, h).Identified)
}
