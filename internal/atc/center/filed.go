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
// A centre has the filed flight plan whether or not it was ever handed a strip.
// Into Toronto the console's shared store was lost mid-flight, the strip with
// it, and "request descend via the NUBER6 arrival" was answered "say requested
// altitude" because nothing here knew where the aircraft was going — while the
// plan the pilot had filed, KCVG to CYYZ, had been fetched again a minute
// before (C50).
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
	// destination alone, the same way round. A plan with no route still says
	// where the aircraft is going, and where it is going is all the descent is
	// planned to: the route only says which arrival or crossing fix applies,
	// and without one the descent is planned on distance from the field. The
	// console's own flights file no route, because the timetable records none,
	// and they stayed at cruise until the pilot asked for lower (#1049).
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
