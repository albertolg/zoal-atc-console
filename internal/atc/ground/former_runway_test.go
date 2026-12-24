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

// A taxi asked for by the number on the sign is a taxi to the runway, named as
// the chart names it, and the report at its hold line is understood as well.
func TestATaxiToARunwaysOldNumberIsToItsNumberNow(t *testing.T) {
	field := faaComplex()
	field.Runways[1].Ends[0].Ident, field.Runways[1].Ends[0].Former = "15", "14"
	field.Runways[1].Ends[1].Ident, field.Runways[1].Ends[1].Former = "33", "32"
	for i := range field.Nodes {
		if field.Nodes[i].Runway == "14" {
			field.Nodes[i].Runway = "15"
		}
	}
	h, err := scenario.New(ground.New(ground.Dependencies{
		Stations: stations(),
		Model: &speaking{turns: []judgementStub{
			{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 14"}},
			{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
		}},
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return field, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	h.World(at("nramp"))

	result, err := h.Pilot(context.Background(), "ready to taxi, runway one four")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "runway one five")
	assert.NotContains(t, result.Transmission.Text, "one four")

	h.World(at("hold14"))
	held, err := h.Pilot(context.Background(), "holding short runway one four")
	require.NoError(t, err)
	require.Len(t, held.Coordination, 1, "offered to Tower")
	assert.Contains(t, string(held.Coordination[0].Payload), `"runway":"15"`)
}
