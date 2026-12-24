package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

func modules() []contract.Module {
	return []contract.Module{
		delivery.New(delivery.Dependencies{}),
		ground.New(ground.Dependencies{}),
		tower.New(tower.Dependencies{}),
		departure.New(departure.Dependencies{}),
		approach.New(approach.Dependencies{}),
		center.New(center.Dependencies{}),
		oceanic.New(oceanic.Dependencies{}),
	}
}

func TestEveryControllerIsAnIndependentExecutableModule(t *testing.T) {
	seen := map[contract.Role]bool{}
	for _, module := range modules() {
		definition := module.Definition()
		t.Run(string(definition.Role), func(t *testing.T) {
			require.NoError(t, definition.Validate())
			assert.False(t, seen[definition.Role])

			runner := atcruntime.NewRunner(atcruntime.NewMemoryStateStore(), atcruntime.RunnerConfig{})
			result, err := runner.Execute(context.Background(), module, contract.Input{
				EventID:    "conformance-" + string(definition.Role),
				Kind:       contract.InputWorldChanged,
				Flight:     contract.FlightView{ID: "flight-1"},
				Station:    contract.StationView{ID: "station-1", Role: definition.Role},
				WorldEvent: &contract.WorldEvent{Kind: "conformance"},
			})
			require.NoError(t, err)
			assert.False(t, result.Duplicate)
			// An aircraft that has done nothing but exist leaves every
			// controller's state where it found it. The turn still commits —
			// it is in the inbox, and replaying it republishes this outcome —
			// but a role that took a version here would be inventing state
			// from a position report, and at one report every couple of
			// seconds no slower turn could ever commit against it.
			assert.Equal(t, uint64(0), result.StateVersion)
		})
		seen[definition.Role] = true
	}
	assert.ElementsMatch(t, contract.Roles, mapKeys(seen))
}

func mapKeys(values map[contract.Role]bool) []contract.Role {
	out := make([]contract.Role, 0, len(values))
	for role := range values {
		out = append(out, role)
	}
	return out
}
