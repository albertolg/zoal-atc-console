package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// aheadOnRoute is the fix a vector ends toward: the one it was turned for, or
// the first after it on the route that the aircraft has not yet passed.
//
// A vector lasts minutes and the aircraft keeps flying. Out of Haneda AC21 was
// turned for traffic on its way to BEKLA and, still on the heading, flew past
// it three miles abeam. Had the vector ended then, it would have ended "proceed
// direct BEKLA" with BEKLA behind the aircraft, when the next point on Y18 was
// OLBER, twenty-five miles ahead (P43). A direct clearance sends the aircraft
// on along its route, never back to a point it has already flown over.
//
// The points come from the filed plan, which lists every fix the route passes
// through. The route string does not: "BEKLA Y18 PIGAP" says nothing of
// OLBER. A point is passed once the aircraft is beyond it along the leg to the
// next one. The last point is never passed, because there is nothing after it
// to be sent to instead. Without a plan, or one that does not list the fix, the
// answer is the fix the vector was turned for, as it always was.
func (m *Module) aheadOnRoute(ctx context.Context, input contract.Input, toward string) string {
	points := m.routePoints(ctx, input)
	start := -1
	for i, point := range points {
		if strings.EqualFold(point.Ident, toward) {
			start = i
			break
		}
	}
	if start < 0 {
		return toward
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return toward
	}
	for i := start; i < len(points)-1; i++ {
		if !passed(ownship, points[i], points[i+1]) {
			return points[i].Ident
		}
	}
	return points[len(points)-1].Ident
}

// routePoints is the filed plan's points, where the plan is this flight's from
// this field.
func (m *Module) routePoints(ctx context.Context, input contract.Input) []contract.Fix {
	if m.plans == nil {
		return nil
	}
	plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
	if err != nil || !found {
		return nil
	}
	if origin := strings.TrimSpace(plan.Origin); origin != "" && input.Station.Facility != "" &&
		!strings.EqualFold(origin, input.Station.Facility) {
		// A plan filed from somewhere else is a different flight's route.
		return nil
	}
	points := make([]contract.Fix, 0, len(plan.Fixes))
	for _, point := range plan.Fixes {
		fix := point.Position()
		if strings.TrimSpace(point.Ident) != "" && fix.Usable() {
			points = append(points, point)
		}
	}
	return points
}

// passed reports whether the aircraft is beyond this point along the leg from
// it to the next.
func passed(ownship contract.AircraftState, point, next contract.Fix) bool {
	fix := point.Position()
	legEast, legNorth := fix.OffsetMeters(next.Position())
	east, north := fix.OffsetMeters(ownship.Position())
	return east*legEast+north*legNorth > 0
}
