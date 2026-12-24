package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The route out of Montreal eastbound: one fix behind the aircraft at 74 west
// and three ahead of it.
var eastboundFixes = map[string]contract.Fix{
	"WESTO": {Ident: "WESTO", LatitudeDeg: 45.5, LongitudeDeg: -75},
	"ANTEG": {Ident: "ANTEG", LatitudeDeg: 45.5, LongitudeDeg: -73},
	"EASTB": {Ident: "EASTB", LatitudeDeg: 45.5, LongitudeDeg: -72},
	"EASTC": {Ident: "EASTC", LatitudeDeg: 45.5, LongitudeDeg: -71},
}

// directing is the aircraft identified by Montreal at its filed level, with a
// strip whose route the fixes above draw, and then the pilot's next turns.
func directing(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"},
	}}, next...)}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
			DestinationICAO: "LOWW", Route: "DCT WESTO DCT ANTEG DCT EASTB UN491 EASTC",
			AltitudeFt: 35000, CruiseAltitudeFt: 35000, ClearanceID: "cx-1", IssuedBy: "CYUL_DEL",
		}},
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := eastboundFixes[ident]
			return fix, found, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(flying(-74, 35000, 90))
	_, err = h.Pilot(context.Background(), "montreal center, flight level three five zero")
	require.NoError(t, err)
	require.Equal(t, "CZUL_CTR", centerState(t, h).IdentifiedBy)
	return h
}

// Out of CYUL the pilot asked twice for direct ANTEG and was answered from the
// answer sheet (C33). A fix on the filed route ahead of the aircraft is given,
// in Canada as NAV CANADA says it, and read back like any clearance.
func TestADirectToAFixAheadOnTheRouteIsGiven(t *testing.T) {
	h := directing(t,
		judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": "eastb"}},
		judgementStub{Intent: "readback", Confidence: 0.94, Slots: map[string]string{"fix": "EASTB"}},
	)
	result, err := h.Pilot(context.Background(), "montreal center, test one two three, request direct EASTB")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct EASTB.", result.Transmission.Text)
	state := centerState(t, h)
	assert.Equal(t, "EASTB", state.Direct)
	require.NotNil(t, state.DirectClearance)

	readBack, err := h.Pilot(context.Background(), "proceed direct EASTB, test one two three")
	require.NoError(t, err)
	assert.Nil(t, readBack.Transmission, "a correct readback is answered with silence")
	assert.True(t, centerState(t, h).DirectClearance.ReadBack)
}

// A fix the aircraft has passed, or one that is not on its route, is not this
// position's to send it to.
func TestADirectBehindOrOffTheRouteIsUnable(t *testing.T) {
	for _, fix := range []string{"WESTO", "ELSEW"} {
		h := directing(t,
			judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": fix}})
		result, err := h.Pilot(context.Background(), "request direct "+fix)
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Equal(t, "TEST123, unable direct "+fix+".", result.Transmission.Text)
		assert.Empty(t, centerState(t, h).Direct)
	}
}

// Out of Cincinnati "request direct to Romeo India November Tango Echo" was
// written by the model as RINTEG and refused twice (C49). A spelled fix is the
// letters the pilot spelled, whatever the model made of them.
func TestASpelledFixIsTheLettersSpelled(t *testing.T) {
	h := directing(t,
		judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": "EASTBG"}})
	result, err := h.Pilot(context.Background(), "request direct to Echo Alpha Sierra Tango Bravo, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, proceed direct EASTB.", result.Transmission.Text)
}
