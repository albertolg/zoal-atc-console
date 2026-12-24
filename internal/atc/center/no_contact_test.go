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

// Into Chicago on 28 November Toronto Centre handed ACA252 to Cleveland, the
// pilot stayed on Toronto's frequency for 38 minutes, and Cleveland, which got
// every position report, saw the aircraft on another channel 451 times and
// said nothing (C92). The centre an aircraft was handed to, not hearing from
// it, tells the centre that sent it: two minutes after the handoff, again two
// minutes later, and no more.
func TestACentreNotCalledTellsTheOneThatSentTheAircraft(t *testing.T) {
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{}),
		Airspace: torontoAirspace(), Strips: filedTo("DCT ILUSI TICAT1"), Airports: fields(), Stations: published(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	// Handed here, and still tuned to the centre that sent it.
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

	// A pilot who calls is no longer chased.
	h.Tune(centreChannel)
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)
	assert.True(t, centerState(t, h).Identified)
}

// The centre that sent the aircraft, told it never called, says the handoff
// again if the pilot is still on its frequency, though its own repeats have
// run out; and says nothing if the pilot is not there either.
func TestACentreToldThePilotNeverCalledSaysTheHandoffAgain(t *testing.T) {
	for _, here := range []bool{true, false} {
		h := arriving(t, filedTo("DCT ILUSI TICAT1"), near(40, 16000))
		first := handedToApproach(t, h)
		require.Contains(t, first.Transmission.Text, "contact Toronto Terminal")
		for _, miles := range []float64{36, 34, 32} {
			_, err := h.Advance(time.Minute).World(near(miles, 14000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
		}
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
