package center_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Boston, as the airport diagram has it: two of its runways by their ends.
var logan = contract.Surface{AirportID: "KBOS", Runways: []contract.Runway{
	{Ends: []contract.RunwayEnd{{Ident: "04R", LatitudeDeg: 42.3530, LongitudeDeg: -71.0103},
		{Ident: "22L", LatitudeDeg: 42.3771, LongitudeDeg: -70.9984}}, WidthFt: 150},
	{Ends: []contract.RunwayEnd{{Ident: "15R", LatitudeDeg: 42.3826, LongitudeDeg: -71.0238},
		{Ident: "33L", LatitudeDeg: 42.3547, LongitudeDeg: -71.0006}}, WidthFt: 150},
}}

// bostonCentre is Center on a flight to Miami, with Boston's diagram in reach.
func bostonCentre(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(), Settings: switched(true),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KBOS", Name: "General Edward Lawrence Logan Intl", City: "Boston",
				ElevationFt: 20}, icao == "KBOS", nil
		}),
		Surfaces: contract.SurfacesFunc(func(_ context.Context, icao string) (contract.Surface, bool, error) {
			return logan, icao == "KBOS", nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "KZBW_CTR", Facility: "KZBW", Name: "BOSTON", FrequencyHz: centreChannel})
	h.Tune(centreChannel).World(flying(-74, 37000, 180))
	return h
}

// "How long is the runway at Boston Airport? The longest runway." Center had
// eight tools and none could see a runway. The airport tool reads the diagram,
// longest first, and the model's sentence is said when its numbers came from
// there.
func TestTheAirportToolReadsTheRunwaysFromTheDiagram(t *testing.T) {
	var record string
	model := &unplacedModel{intent: "off_procedure", unable: "runway length at KBOS", explain: "look_it_up",
		lookup: []contract.ModelResponse{toolCall("airport", map[string]any{"icao": "KBOS"})}}
	h := bostonCentre(t, model)
	heard, err := h.Pilot(context.Background(), "Boston Center, Air Canada 225. How long is the runway at Boston Airport? The longest runway.")
	require.NoError(t, err)

	// The second round reads what the tool returned, and answers from it.
	model.lookup = append(model.lookup, contract.ModelResponse{})
	model.onLookup = func(request contract.ModelRequest) contract.ModelResponse {
		messages := request.Conversation.Messages
		record = messages[len(messages)-1].Content
		longest := strings.Fields(strings.SplitN(strings.SplitN(record, "longest first: ", 2)[1], " ft", 2)[0])
		return contract.ModelResponse{Text: `{"say":"Boston's longest runway is ` + longest[0] + `, ` + longest[1] + ` feet.","confidence":0.9}`}
	}
	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, record, "runways, longest first: 15R/33L")
	assert.Contains(t, record, "150 ft wide")
	assert.Contains(t, answered.Text, "Boston's longest runway is one five right, three three left")
	assert.Contains(t, answered.Text, "feet")
	assert.NotContains(t, answered.Text, "no information")
}
