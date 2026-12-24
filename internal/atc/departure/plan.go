package departure

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// planVectorNM is how far ahead of the aircraft a heading is drawn.
const planVectorNM = 30

// Plan is where this position intends to end the vector it gave: the heading
// drawn ahead of the aircraft, the place on it the aircraft will be clear of
// the field (endVector's test), and the fix it will then be sent direct to.
// Nothing here is decided; it is the vector's end as endVector would find it
// after this turn.
//
// Only while this position works the aircraft on its own channel with a
// heading outstanding: a direct needs no plan, and an aircraft not on a vector
// is navigating itself.
func (m *Module) Plan(ctx context.Context, turn contract.Turn) (contract.Plan, error) {
	state, err := decodeState(turn.State)
	if err != nil {
		return contract.Plan{}, err
	}
	input := turn.Input
	ownship := input.World.Ownship
	vector := state.Vector
	ownshipPosition := ownship.Position()
	if !input.OnFrequency() || !state.Identified || state.HandedTo != "" || vector == nil || vector.Direct ||
		ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Plan{}, nil
	}
	field, issue := m.field(ctx, input)
	if issue != "" || !field.MagneticVariationKnown {
		return contract.Plan{}, nil
	}
	trueHeading := math.Mod(float64(vector.HeadingDeg)+field.MagneticVariationDeg+360, 360)
	ahead := ownshipPosition.Ahead(trueHeading, planVectorNM, time.Hour)
	plan := contract.Plan{Lines: []contract.PlanLine{{
		Kind: "vector", Label: fmt.Sprintf("heading %03d", vector.HeadingDeg), Points: []geo.Point{ownshipPosition, ahead},
	}}}
	if vector.Spacing != "" || vector.Toward == "" {
		// Ended by the traffic or by the pilot, not at a place.
		return plan, nil
	}
	fieldAt := field.Position()
	endsAt := ownshipPosition
	for nm := 0.0; nm <= planVectorNM; nm += 0.5 {
		endsAt = geo.PointAlong([]geo.Point{ownshipPosition, ahead}, nm)
		if endsAt.DistanceNM(fieldAt) >= directAfterNM {
			break
		}
	}
	toward := m.aheadOnRoute(ctx, input, vector.Toward)
	label := fmt.Sprintf("direct %s once %d nm out and %d ft above the field", toward, directAfterNM, directAboveFieldFt)
	if !vector.ReadBack {
		label += " (not read back yet)"
	}
	plan.Marks = append(plan.Marks, contract.PlanMark{
		Kind: "end_vector", Label: label, Point: endsAt,
		AltitudeFt: int(field.ElevationFt) + directAboveFieldFt,
		DueInNM:    contract.Due(ownshipPosition.DistanceNM(endsAt)),
	})
	if fix, found := m.fix(ctx, input, toward); found {
		if at := fix.Position(); at.Usable() {
			plan.Marks = append(plan.Marks, contract.PlanMark{Kind: "rejoin", Label: toward, Point: at})
			plan.Lines = append(plan.Lines, contract.PlanLine{
				Kind: "direct", Label: "direct " + toward, Points: []geo.Point{endsAt, at},
			})
		}
	}
	return plan, nil
}

var _ contract.Planners = (*Module)(nil)
