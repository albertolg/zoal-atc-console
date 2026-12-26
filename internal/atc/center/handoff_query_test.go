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

// An arrival's handoff names the flight and says it is a handoff, so its first
// one may be shared by load and a second mayday is answered from the record.
func TestAHandoffToApproachAsksForTheFlightAsAHandoff(t *testing.T) {
	mayday := judgementStub{Intent: "distress", Confidence: 0.96, Slots: map[string]string{"problem": "engine failure", "airport": "CYHM"}}
	var asked []contract.SectorQuery
	h, err := scenario.New(center.New(center.Dependencies{
		Model:    &speaking{turns: []judgementStub{{Intent: "check_in", Confidence: 0.95}, mayday, mayday}},
		Airspace: torontoAirspace(), Strips: filedTo("DCT TUKIR Q806 ILUSI TICAT1"),
		Airports: fields(), Stations: published(),
		Sectors: contract.SectorsFunc(func(_ context.Context, query contract.SectorQuery) (contract.StationView, bool, error) {
			if query.Role == contract.RoleApproach {
				asked = append(asked, query)
			}
			return contract.StationView{}, false, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(near(40, 12000))
	_, err = h.Pilot(context.Background(), "Toronto centre, test one two three with you")
	require.NoError(t, err)

	for _, call := range []string{"the first mayday", "the second"} {
		asked = nil
		result, err := h.Pilot(context.Background(), "mayday mayday, engine failure, request Hamilton")
		require.NoError(t, err)
		require.NotNil(t, result.Transmission)
		assert.Contains(t, result.Transmission.Text, "contact Toronto Terminal", call)
		handoffs := 0
		for _, query := range asked {
			assert.NotEmpty(t, query.Flight, call)
			if query.Handoff {
				handoffs++
			}
		}
		assert.Equal(t, 1, handoffs, "%s: one handoff", call)
	}
}
