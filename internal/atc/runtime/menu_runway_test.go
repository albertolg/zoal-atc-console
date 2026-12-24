package runtime_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// The cockpit speaks a button's sentence as it is written, so a runway's side
// reaches it as a word, in an option as much as in an item. The label is read
// rather than heard and keeps the published identifier, and so does the key.
func TestAMenuSaysTheRunwaysSide(t *testing.T) {
	stateClient, _ := redisClients(t)
	surfaces := contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{{Ident: "15L"}, {Ident: "33R"}}},
		}}, true, nil
	})
	module := ground.New(ground.Dependencies{Model: &contract.AbsentModel{}, Surfaces: surfaces})
	runner := atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{})

	input := radioCheckInput()
	input.Kind, input.Transcript, input.MenuWanted = contract.InputMenuWanted, nil, &contract.MenuWanted{}
	input.Station.Facility = "CYYZ"
	input.Flight.Language = contract.LanguageFrench
	menu, _, offered, err := runner.Menu(context.Background(), module, input)
	require.NoError(t, err)
	require.True(t, offered)

	item, found := menu.Offered("taxi_runway:15L")
	require.True(t, found, "%+v", menu.Items)
	assert.Equal(t, "Runway 15L", item.Label)
	assert.Contains(t, item.Sentence, "request taxi to runway 15 left")
	assert.Contains(t, item.Said, "demande roulage vers la piste 15 gauche")
}
