package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// centreSeat is the field's Approach worked from the centre's channel, the way
// routing binds it at a field that publishes no approach control.
func centreSeat(t *testing.T, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	h, err := scenario.New(approach.New(approach.Dependencies{
		Model: &speaking{turns: turns}, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
				{Ends: []contract.RunwayEnd{threshold08R, farEnd()}},
			}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CYOW_CZUL_CTR_APP", Facility: "CYOW", Name: "MONTREAL",
		FrequencyHz: approachChannel, CombinedWith: contract.RoleCenter,
	})
	h.Tune(approachChannel)
	return h
}

// At a field with no approach control the centre is the approach controller, on
// its own channel, so its handoff to the field's Approach seat is the same
// controller carrying on: the aircraft is identified already, and the pilot is
// not asked to call again.
func TestTheCentresOwnApproachSeatTakesTheArrivalIdentified(t *testing.T) {
	h := centreSeat(t, judgementStub{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "08R"}})
	h.World(relativeTo(20, -3, 99, 6000))
	handed, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleApproach,
		FromStation: "CZUL_CTR",
		Payload:     []byte(`{"callsign":"TEST123","altitudeFt":6000,"sameChannel":true}`),
	})
	require.NoError(t, err)
	assert.Nil(t, handed.Transmission, "the same controller says nothing to take over")
	require.True(t, approachState(t, h).Identified)

	// The seat works it, with vectors or the approach, without waiting for a
	// call.
	var said []string
	for _, at := range []contract.WorldView{relativeTo(17, -3, 99, 4000), relativeTo(12, -1, 85, 3000), relativeTo(8, 0.2, 99, 3000)} {
		result, err := h.Advance(flown).World(at).WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if result.Transmission != nil {
			said = append(said, result.Transmission.Text)
			if strings.Contains(result.Transmission.Text, "cleared") {
				_, err := h.Pilot(context.Background(), "three thousand until established, cleared ILS runway zero eight right approach")
				require.NoError(t, err)
			}
		}
	}
	t.Logf("said: %q", said)
	joined := strings.Join(said, " | ")
	assert.Contains(t, joined, "cleared ILS runway zero eight right approach")
	assert.Contains(t, joined, "contact")
}
