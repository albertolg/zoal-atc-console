package center

import (
	"context"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Plan is where this position intends to start an arrival down: the top of
// descent the same plans observe works from, placed on the track they measure
// along, and where the descent ends. Nothing here is decided; it is the plan
// as it stands after this turn, for an operator to lay beside the track the
// aircraft flies and the moment the descent was actually given.
//
// It answers only while this position is working the aircraft on its own
// channel and in the air, which is when observe would act on it.
func (m *Module) Plan(ctx context.Context, turn contract.Turn) (contract.Plan, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Plan{}, err
	}
	input := turn.Input
	ownship := input.World.Ownship
	if !input.OnFrequency() || handedHere(state, input) || ownship.OnGround ||
		state.handedOnBy(input.Station.ID) || (ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0) {
		return contract.Plan{}, nil
	}
	if !state.DescendVia && !state.ViaCancelled {
		if plan, planned := m.planArrival(ctx, input); planned {
			return m.descendViaPlan(ctx, ownship, plan), nil
		}
	}
	if plan, planned := m.profileDescent(ctx, state, input); planned {
		return m.profilePlan(ctx, input, plan), nil
	}
	return contract.Plan{}, nil
}

// descendViaPlan draws "descend via" where it is due, along the arrival.
func (m *Module) descendViaPlan(ctx context.Context, ownship contract.AircraftState, plan arrivalPlan) contract.Plan {
	path, fixes := m.pathAhead(ctx, ownship, plan.legs, "")
	out := contract.Plan{Marks: []contract.PlanMark{{
		Kind:       "top_of_descent",
		Label:      fmt.Sprintf("descend via %s%s", plan.procedure.Ident, bottomLabel(plan.bottomFt)),
		Point:      geo.PointAlong(path, plan.dueInNM),
		AltitudeFt: int(ownship.AltitudeFtMSL),
		DueInNM:    contract.Due(plan.dueInNM),
	}}}
	for _, fix := range fixes {
		if ceiling := restrictionCeiling(fix.leg); ceiling > 0 && ownship.AltitudeFtMSL > float64(ceiling) {
			out.Marks = append(out.Marks, contract.PlanMark{
				Kind: "restriction", Label: fix.leg.Fix + " " + fix.leg.AltitudeRule + fmt.Sprint(ceiling),
				Point: geo.At(fix.latitude, fix.longitude), AltitudeFt: ceiling,
			})
		}
	}
	if len(path) > 1 {
		out.Lines = []contract.PlanLine{{Kind: "descent_path", Label: plan.procedure.Ident, Points: path}}
	}
	return out
}

// profilePlan draws a descent this position plans itself: to the crossing fix
// on the arrival where there is one, otherwise toward the field, ending at the
// ring the terminal controller takes the aircraft at.
func (m *Module) profilePlan(ctx context.Context, input contract.Input, plan descentPlan) contract.Plan {
	ownship := input.World.Ownship
	var path []geo.Point
	var end contract.PlanMark
	if plan.fix != "" {
		procedure, field, _ := m.arrival(ctx, input)
		legs := procedure.Path(m.arrivalRunways(ctx, input, field, procedure)[0], m.arrivalTransition(ctx, input, procedure))
		var fixes []placedLeg
		path, fixes = m.pathAhead(ctx, ownship, legs, plan.fix)
		if n := len(fixes); n > 0 {
			end = contract.PlanMark{
				Kind: "crossing", Label: "cross " + plan.fix + " at " + fmt.Sprint(plan.targetFt),
				Point: geo.At(fixes[n-1].latitude, fixes[n-1].longitude), AltitudeFt: plan.targetFt,
			}
		}
	} else {
		_, field, _ := m.arrival(ctx, input)
		here, there := ownship.Position(), field.Position()
		path = []geo.Point{here, there}
		end = contract.PlanMark{
			Kind: "level_by", Label: fmt.Sprintf("level %d by the handoff", plan.targetFt),
			Point:      geo.PointAlong(path, here.DistanceNM(there)-handoffNM),
			AltitudeFt: plan.targetFt,
		}
	}
	out := contract.Plan{Marks: []contract.PlanMark{{
		Kind: "top_of_descent", Label: fmt.Sprintf("descend to %d", plan.targetFt),
		Point: geo.PointAlong(path, plan.dueInNM), AltitudeFt: int(ownship.AltitudeFtMSL),
		DueInNM: contract.Due(plan.dueInNM),
	}}}
	if end.Kind != "" {
		out.Marks = append(out.Marks, end)
	}
	if len(path) > 1 {
		out.Lines = []contract.PlanLine{{Kind: "descent_path", Points: path}}
	}
	return out
}

// pathAhead is the aircraft and then the fixes of a path it has still to fly,
// placed the way the descent plans place them, ending at until where that is
// named.
func (m *Module) pathAhead(ctx context.Context, ownship contract.AircraftState, legs []contract.ProcedureLeg, until string) ([]geo.Point, []placedLeg) {
	path := []geo.Point{ownship.Position()}
	if m.fixes == nil {
		return path, nil
	}
	points, _ := m.placeLegs(ctx, ownship, legs)
	ahead := points[notYetPassed(ownship, points):]
	var kept []placedLeg
	for _, point := range ahead {
		path = append(path, geo.At(point.latitude, point.longitude))
		kept = append(kept, point)
		if until != "" && strings.EqualFold(point.leg.Fix, until) {
			break
		}
	}
	return path, kept
}

func bottomLabel(feet int) string {
	if feet <= 0 {
		return ""
	}
	return fmt.Sprintf(" to %d", feet)
}

var _ contract.Planners = (*Module)(nil)
