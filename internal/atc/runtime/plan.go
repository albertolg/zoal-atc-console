package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PlanRecord is one position's plan for one flight, as it stood after a turn.
//
// Like a menu it is a projection and not an outcome: it commits nothing, is on
// no stream a controller or the activation carrier reads, and only the newest
// is kept. A position that worked the flight and has nothing in mind now
// replaces its last plan with an empty one, so a top of descent that was
// given stops being drawn.
type PlanRecord struct {
	Role         contract.Role `json:"role"`
	FlightID     string        `json:"flight_id"`
	StationID    string        `json:"station_id,omitempty"`
	StateVersion uint64        `json:"state_version"`
	At           time.Time     `json:"at"`
	Plan         contract.Plan `json:"plan"`
}

// PlanSink keeps the newest plan per flight and position.
type PlanSink interface {
	Keep(ctx context.Context, record PlanRecord) error
}

// Plan is what a role intends for a flight, read from its state as it stands
// now. A module that plans nothing answers false.
func (r *Runner) Plan(ctx context.Context, module contract.Module, input contract.Input) (contract.Plan, uint64, bool, error) {
	planners, ok := module.(contract.Planners)
	if !ok || r == nil || r.store == nil {
		return contract.Plan{}, 0, false, nil
	}
	turn, err := r.standing(ctx, module, input)
	if err != nil {
		return contract.Plan{}, 0, false, err
	}
	plan, err := planners.Plan(ctx, turn)
	if err != nil {
		return contract.Plan{}, 0, false, fmt.Errorf("atc runtime: %s plan: %w", module.Definition().Role, err)
	}
	if err := plan.Validate(); err != nil {
		return contract.Plan{}, 0, false, err
	}
	return plan, turn.StateVersion, true, nil
}

// Plan is the hosted role's plan for an input.
func (h *Host) Plan(ctx context.Context, input contract.Input) (contract.Plan, uint64, bool, error) {
	module, ok := h.registry.Module(input.Station.Role)
	if !ok {
		return contract.Plan{}, 0, false, fmt.Errorf("atc runtime: no %s controller is hosted here", input.Station.Role)
	}
	return h.runner.Plan(ctx, module, input)
}

// keepPlan records the position's plan as it stands after this input. Always
// best effort: a plan is for an operator to look at, and one that was not kept
// is replaced by the next activation's two seconds later.
func (w *Worker) keepPlan(ctx context.Context, input contract.Input) {
	if w.config.Plans == nil || input.Flight.ID == "" {
		return
	}
	plan, version, planned, err := w.host.Plan(ctx, input)
	if err == nil && planned {
		err = w.config.Plans.Keep(ctx, PlanRecord{
			Role: input.Station.Role, FlightID: input.Flight.ID, StationID: input.Station.ID,
			StateVersion: version, At: w.now(), Plan: plan,
		})
	}
	if err != nil {
		slog.Default().Debug("controller plan not kept", "role", input.Station.Role,
			"flight_id", input.Flight.ID, "error", err)
	}
}
