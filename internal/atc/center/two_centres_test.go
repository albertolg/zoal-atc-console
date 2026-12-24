package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Into Chicago Cleveland cleared the arrival and said "contact Chicago Center"
// two seconds later (C55). The arrival is read back before the aircraft goes.
func TestAnArrivalJustClearedHoldsTheHandoff(t *testing.T) {
	h := arriving(t, filedTo("DCT TUKIR Q806 ILUSI TICAT1"), near(100, 34000))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Contains(t, cleared.Transmission.Text, "TICAT one arrival")

	h.World(near(40, 16000))
	held, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if held.Transmission != nil {
		assert.NotContains(t, held.Transmission.Text, "contact", "not before the arrival is read back")
	}
	assert.Empty(t, centerState(t, h).HandedTo)
}

// A reminder of an instruction is the business of the position working the
// aircraft. Chicago reminded the pilot of Cleveland's crossing before it had
// identified them.
func TestAReminderFromAPositionThatHasNotIdentifiedTheAircraftIsNotSaid(t *testing.T) {
	h := identified(t, judgementStub{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}})
	_, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	assigned := centerState(t, h).Assigned
	require.NotNil(t, assigned)

	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	result, err := h.TimerID(context.Background(), assigned.ID+":readback", "center.readback_overdue")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "center_reminder_not_this_positions", result.NoActionReason)
}

// A first call to a centre naming no level is the check-in. Into Chicago
// "descend via WYNDE three arrival" was answered "say requested altitude",
// and the crossing Cleveland had given and never heard back is what stands.
func TestAFirstCallWithNoLevelIsTheCheckInAndTheUnconfirmedLevelIsRestated(t *testing.T) {
	h := identified(t,
		judgementStub{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"}},
		judgementStub{Intent: "altitude_request", Confidence: 0.9},
	)
	given, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, given.Transmission)
	require.False(t, centerState(t, h).Assigned.ReadBack)

	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000})
	h.Tune(133400000).World(flying(-81, 23000, 270))
	result, err := h.Pilot(context.Background(), "toronto center, descend via the arrival")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "say requested altitude")
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.Contains(t, result.Transmission.Text, "flight level three seven zero")
	assert.Equal(t, "CZYZ_CTR", centerState(t, h).IdentifiedBy)
}
