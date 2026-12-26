package center_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// When an aircraft handed to a centre does not call, that centre tells the one
// that sent it: two minutes after the handoff, once more two minutes later, and
// then not again.
func TestACentreNotCalledTellsTheOneThatSentTheAircraft(t *testing.T) {
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: filedTo("DCT ILUSI TICAT1"), Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	// The aircraft is handed here and still tuned to the centre that sent it.
	h.Tune(124025000).World(near(120, 37000))
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleCenter, FromStation: "KZOB_CTR",
		Payload: []byte(`{"callsign":"TEST123","altitudeFt":37000,"fromStation":"KZOB_CTR"}`),
	})
	require.NoError(t, err)

	calls := 0
	for _, after := range []time.Duration{time.Minute, 70 * time.Second, time.Minute, time.Minute, 2 * time.Minute, 2 * time.Minute} {
		result, err := h.Advance(after).World(near(110, 37000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, result.Transmission, "the pilot is not on this frequency")
		for _, coordination := range result.Coordination {
			if coordination.Kind == "center.no_contact" {
				calls++
				assert.Equal(t, "KZOB_CTR", coordination.StationID)
				assert.Equal(t, contract.RoleCenter, coordination.To)
			}
		}
	}
	assert.Equal(t, 2, calls, "two minutes after the handoff, two more after that, and no more")

	// Once the pilot calls, the reports stop.
	h.Tune(centreChannel)
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	assert.True(t, centerState(t, h).Identified)
}

// A centre told that the pilot never called repeats the handoff if the pilot is
// still on its frequency, even when its own repeats have run out. If the pilot
// is not there either, it says nothing.
func TestACentreToldThePilotNeverCalledSaysTheHandoffAgain(t *testing.T) {
	for _, here := range []bool{true, false} {
		h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
		first := handedToApproach(t, h)
		require.Contains(t, first.Transmission.Text, "contact Toronto Terminal")
		for _, miles := range []float64{36, 34, 32} {
			require.NoError(t, h.Played(context.Background()))
			_, err := h.Advance(time.Minute).World(near(miles, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
		}
		require.NoError(t, h.Played(context.Background()))
		if !here {
			h.Tune(124025000)
		}
		told, err := h.Advance(time.Minute).Coordination(context.Background(), contract.CoordinationEvent{
			Kind: "center.no_contact", From: contract.RoleCenter, To: contract.RoleCenter, FromStation: "CYYZ_APP",
			Payload: []byte(`{"fromStation":"CYYZ_APP"}`),
		})
		require.NoError(t, err)
		if here {
			require.NotNil(t, told.Transmission)
			assert.Equal(t, first.Transmission.Text, told.Transmission.Text)
		} else {
			assert.Nil(t, told.Transmission)
			assert.Equal(t, "center_no_contact_not_on_this_frequency", told.NoActionReason)
		}
	}
}
