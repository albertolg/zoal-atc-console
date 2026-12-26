//go:build model

// The sector question against the model that will actually answer it.
//
// The deterministic tests cover the plumbing, the caching, the confidence gate
// and every way this fails safely. Only a live model can show that the answer
// itself is right, so this suite is behind the `model` tag and out of `make
// gate`, which must run on a machine with no provider.
//
// It asserts which published position was chosen, never a confidence value or
// the provider's prose. The names are the ones X-Plane publishes for these
// fields.
package routing_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// perSector bounds one call. The sector task is decoded with reasoning off and
// a 128-token budget, so a call that takes longer than this points at the
// transport rather than the prompt.
const perSector = 45 * time.Second

func liveModel(t *testing.T) contract.LanguageModel {
	t.Helper()
	provider, name := llmtest.Open(t, perSector)
	t.Logf("model %s", name)
	return &liveProvider{provider}
}

type liveProvider struct{ provider llm.Backend }

func (l *liveProvider) Invoke(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	result, err := l.provider.Generate(ctx, request.Task, request.Prompt)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: result.Text,
		Provider: l.provider.Name(), CompletedAt: time.Now(),
	}, nil
}

// Three Ground positions whose names split the field geographically.
func TestTheModelPlacesAnAircraftAmongTorontosGroundPositions(t *testing.T) {
	d, err := routing.NewDirectory(pearson(), routing.DirectoryConfig{SectorModel: liveModel(t)})
	require.NoError(t, err)

	for _, test := range []struct {
		name    string
		bearing float64
		meters  float64
		want    contract.FrequencyHz
	}{
		{"the south apron is Ground South", 180, 1500, 121900000},
		{"the north apron is Ground North", 0, 1500, 121650000},
		{"and the middle of the field is Ground Center", 45, 300, 119100000},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), perSector)
			defer cancel()
			started := time.Now()
			station, found, err := d.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround, At: offField(test.bearing, test.meters, true)})
			took := time.Since(started)
			require.NoError(t, err)
			require.True(t, found, "the names carry the split, so this must answer")
			t.Logf("chose %q on %d, in %s", station.Name, station.FrequencyHz, took.Round(time.Millisecond))
			assert.Equal(t, test.want, station.FrequencyHz)
		})
	}
}

// Both of Toronto's departure sectors are published as "Departures". Nothing in
// that says which one works an aircraft, and the model has to say so rather
// than pick.
func TestTheModelDeclinesNamesThatCarryNoSplit(t *testing.T) {
	d, err := routing.NewDirectory(pearson(), routing.DirectoryConfig{SectorModel: liveModel(t)})
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), perSector)
	defer cancel()
	_, found, err := d.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleDeparture, At: offField(90, 2000, false)})
	require.NoError(t, err)
	assert.False(t, found,
		"two positions both published as \"Departures\" distinguish nothing")
}
