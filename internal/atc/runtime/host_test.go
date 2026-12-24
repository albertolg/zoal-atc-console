package runtime_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

func TestHostUsesOnlyTheExplicitlyAssignedRole(t *testing.T) {
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(atcruntime.NewMemoryStateStore(), atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	_, err = host.Execute(context.Background(), contract.Input{
		EventID: "tower-turn", Kind: contract.InputWorldChanged,
		Flight:     contract.FlightView{ID: "flight-1"},
		Station:    contract.StationView{ID: "tower", Role: contract.RoleTower},
		WorldEvent: &contract.WorldEvent{Kind: "runway"},
	})
	assert.ErrorContains(t, err, "no tower controller")
}
