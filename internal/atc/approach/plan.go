package approach

import (
	"context"
	"fmt"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Plan is the pattern this position is vectoring an arrival round: the final
// approach course, the end of the downwind it turns base at, the base, and the
// point the intercept joins final. It is the same geometry turnOntoFinal reads
// from where the aircraft is now, so as the aircraft comes down the turn in
// moves with it, the way the gate does.
//
// Only while this position is vectoring the aircraft and has not cleared it;
// a cleared arrival is drawn by its approach, not by a plan.
func (m *Module) Plan(ctx context.Context, turn contract.Turn) (contract.Plan, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Plan{}, err
	}
	input := turn.Input
	vectoring := state.Vectoring
	if !input.OnFrequency() || !state.Identified || state.HandedTo != "" || vectoring == nil ||
		state.Approach != nil || input.World.Ownship.OnGround {
		return contract.Plan{}, nil
	}
	if position := input.World.Ownship.Position(); !position.Usable() {
		// A turn that brought no position: the pattern runs from where the
		// aircraft is, and there is nowhere to start it. Planned from 0,0 it
		// was refused, and logged, on every such turn; the next position
		// report draws it again.
		return contract.Plan{}, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return contract.Plan{}, nil
	}
	var procedure contract.Procedure
	for _, published := range field.Approaches(vectoring.Runway) {
		if published.Ident == vectoring.Ident {
			procedure = published
		}
	}
	if procedure.Ident == "" {
		return contract.Plan{}, nil
	}
	f, drawn := m.finalFor(ctx, input, vectoring.Runway, procedure)
	if !drawn {
		return contract.Plan{}, nil
	}
	return f.plan(input.World.Ownship, procedure.Ident), nil
}

// plan is the pattern round this final from where the aircraft is.
func (f *final) plan(ownship contract.AircraftState, ident string) contract.Plan {
	gate := f.gate(ownship)
	if f.converging(ownship) {
		gate = f.leastGate(ownship)
	}
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	side, beside := 1.0, f.downwindOffset(ownship)
	if left < 0 {
		side = -1
	}
	toward := joinLateralNM / math.Tan(interceptAngleDeg*math.Pi/180)
	downwindEnd := f.at(gate, side*beside)
	baseEnd := f.at(gate, side*joinLateralNM)
	join := f.at(gate-toward, 0)
	threshold := geo.At(f.thresholdLat, f.thresholdLon)
	finalOut := f.at(math.Max(gate+3, interceptMaxNM), 0)

	join_ := contract.PlanMark{Kind: "join", Label: fmt.Sprintf("join %s %.0f nm", ident, gate-toward), Point: join}
	if f.interceptFt > 0 {
		join_.AltitudeFt = f.interceptFt
		join_.Label += fmt.Sprintf(" at %d", f.interceptFt)
	}
	ownshipPosition := ownship.Position()
	turnBase := contract.PlanMark{
		Kind: "turn_base", Label: fmt.Sprintf("turn base, %.0f nm final", gate), Point: downwindEnd,
		DueInNM: contract.Due(ownshipPosition.DistanceNM(downwindEnd)),
	}
	if f.converging(ownship) {
		turnBase.Label = fmt.Sprintf("turn in, %.0f nm final", gate)
	}
	return contract.Plan{
		Marks: []contract.PlanMark{turnBase, join_},
		Lines: []contract.PlanLine{
			{Kind: "final", Label: ident + " " + f.runway, Points: []geo.Point{finalOut, threshold}},
			{Kind: "pattern", Label: "downwind, base, intercept",
				Points: []geo.Point{ownship.Position(), downwindEnd, baseEnd, join}},
		},
	}
}

// at is the place outboundNM out along the extended centreline and leftNM to
// its left, looking toward the runway.
func (f *final) at(outboundNM, leftNM float64) geo.Point {
	east := -f.unitEast*outboundNM*metersPerNauticalMile - f.unitNorth*leftNM*metersPerNauticalMile
	north := -f.unitNorth*outboundNM*metersPerNauticalMile + f.unitEast*leftNM*metersPerNauticalMile
	return geo.At(
		f.thresholdLat+north/metersPerDegreeLatitude,
		f.thresholdLon+east/(metersPerDegreeLatitude*math.Cos(f.thresholdLat*math.Pi/180)),
	)
}

var _ contract.Planners = (*Module)(nil)
