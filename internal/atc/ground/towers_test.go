package ground_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// An aircraft is offered to the Tower position the pilot is then sent to.
//
// At KLAX on 8 December FFT3303 landed 25L with Tower North and taxied in
// across 25R. The offer named no position, so it went to Tower North, which
// had worked the aircraft last, and agreed the crossing; the pilot was sent to
// Tower South, which knew of none and told an arrival it was holding short for
// departure. It sat at the line for two hours (G90).
func TestACrossingIsOfferedToTheTowerThePilotIsSentTo(t *testing.T) {
	const southChannel contract.FrequencyHz = 120950000
	north := contract.StationView{ID: "FAA_COMPLEX_TWR", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel}
	south := contract.StationView{ID: "FAA_COMPLEX_TWR_2", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: southChannel}
	working := south
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
			{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
			{Intent: "crossing_request", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		}},
		Surfaces: surfaces(),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{north, south}, nil
		}),
		Sectors: contract.SectorsFunc(func(_ context.Context, _ string, role contract.Role, _ contract.AircraftState) (contract.StationView, bool, error) {
			return working, role == contract.RoleTower, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel).World(at("gate12"))
	_, err = h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)

	offered, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	require.Len(t, offered.Coordination, 1)
	assert.Equal(t, south.ID, offered.Coordination[0].StationID, "the position the pilot will be told to contact")

	// The field answers with another position between the offer and the
	// answer to it. The one that agreed is still the one that has them.
	working = north
	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "14"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower one two zero point niner five")

	again, err := h.Pilot(context.Background(), "request crossing runway one four")
	require.NoError(t, err)
	require.NotNil(t, again.Transmission)
	assert.Contains(t, again.Transmission.Text, "contact Tower one two zero point niner five", "and when they ask again")
}
