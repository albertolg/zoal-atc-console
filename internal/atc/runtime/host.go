package runtime

import (
	"context"
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Host selects exactly one explicitly assigned controller and executes it.
// Frequency/coverage routing happens before this boundary; Host never infers a
// role from phase, altitude or a generic radar category.
type Host struct {
	registry *Registry
	runner   *Runner
}

func NewHost(registry *Registry, runner *Runner) (*Host, error) {
	if registry == nil || runner == nil {
		return nil, fmt.Errorf("atc runtime: registry and runner are required")
	}
	return &Host{registry: registry, runner: runner}, nil
}

func (h *Host) Execute(ctx context.Context, input contract.Input) (Result, error) {
	module, ok := h.registry.Module(input.Station.Role)
	if !ok {
		return Result{}, fmt.Errorf("atc runtime: no %s controller is hosted here", input.Station.Role)
	}
	return h.runner.Execute(ctx, module, input)
}

func (h *Host) Roles() []contract.Role { return h.registry.Roles() }

// Positional reports a role hosted here that keeps memory per position.
func (h *Host) Positional(role contract.Role) bool { return h.runner.Positional(role) }

// Positions is every position of a role holding a record of a flight.
func (h *Host) Positions(ctx context.Context, flightID string, role contract.Role) ([]string, error) {
	return h.runner.Positions(ctx, flightID, role)
}
