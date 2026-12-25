package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// filed is where this flight is going and the route it is going by: the strip
// Delivery wrote when it cleared the aircraft, and where there is none, the
// plan the pilot filed.
//
// A centre has the filed flight plan whether or not it was ever handed a strip,
// and the strip can be lost with the shared store.
func (m *Module) filed(ctx context.Context, input contract.Input) (destination, route string, ok bool) {
	var stripped, planned contract.FlightPlan
	if m.strips != nil {
		strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
		if err == nil && onTheBoard {
			stripped = contract.FlightPlan{Destination: strip.DestinationICAO, Route: strip.Route}
		}
	}
	if m.plans != nil {
		plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
		if err == nil && found {
			planned = plan
		}
	}
	// A destination and a route, from the strip and then from the plan; then a
	// destination alone, the same way round. A destination without a route is
	// enough to plan a descent on distance from the field, and the console's
	// own flights file no route because the timetable records none.
	for _, wanted := range []bool{true, false} {
		for _, candidate := range []contract.FlightPlan{stripped, planned} {
			destination := strings.ToUpper(strings.TrimSpace(candidate.Destination))
			if destination == "" || wanted && strings.TrimSpace(candidate.Route) == "" {
				continue
			}
			return destination, candidate.Route, true
		}
	}
	return "", "", false
}
