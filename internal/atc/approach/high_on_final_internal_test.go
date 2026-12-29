package approach

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// highGround is ground of one height everywhere.
type highGround float64

func (g highGround) Ground(context.Context, []geo.Point) (float64, bool, error) {
	return float64(g), true, nil
}

func (g highGround) Minimum(_ context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	return contract.TerrainMinimum{AltitudeFt: int(g) + 2000, Basis: contract.TerrainMesh, At: query.Path[0]}, nil
}

// An aircraft far too high on its final is cleared all the same in an emergency,
// and where the ground leaves no vector to give it.
func TestAnAircraftTooHighOnFinalIsClearedWhereItCannotBeVectored(t *testing.T) {
	for name, change := range map[string]func(a *flownOn){
		"in an emergency":    func(a *flownOn) { a.state.Emergency = &Emergency{} },
		"high ground around": func(a *flownOn) { a.m.terrain = highGround(20000) },
	} {
		t.Run(name, func(t *testing.T) {
			high := ohareArrival(8, 0, 270, 9000)
			high.state.Vectoring = nil
			change(high)
			rec := &recorder{}
			outcome, said, err := high.m.startVectors(t.Context(), rec, high.state, high.input)
			require.NoError(t, err)
			require.True(t, said)
			require.NotNil(t, outcome.Transmission)
			assert.Contains(t, outcome.Transmission.Text, "cleared ILS")
		})
	}
	high := ohareArrival(8, 0, 270, 9000)
	high.state.Vectoring = nil
	outcome, _, err := high.m.startVectors(t.Context(), &recorder{}, high.state, high.input)
	require.NoError(t, err)
	require.NotNil(t, outcome.Transmission)
	assert.NotContains(t, outcome.Transmission.Text, "cleared ILS", "and otherwise it is not")
}
