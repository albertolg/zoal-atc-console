package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival at this position's field, on a channel an approach seat works
// too, is that seat's.
//
// Where a field publishes one radar channel, routing binds Departure to it
// beside Approach, and the cockpit is offered both roles' calls on it as one
// menu with one button per label. Both offered "Check in", so the button
// belonged to whichever role's menu arrived last: out of Seville on 30
// November a departure's check-in reached Approach. An arrival's could reach
// this position the same way, which works departures and sequences nobody.
// So this position offers nothing to an aircraft that is landing here, has
// not been handed here by the tower, and did not depart here.

// arrivalForApproach reports that the aircraft is landing at this position's
// field, is nothing this position is expecting or departed, and that an
// approach seat works this position's channel.
func (m *Module) arrivalForApproach(ctx context.Context, state State, input contract.Input) bool {
	if m.stations == nil || input.Station.FrequencyHz == 0 || state.DepartureRunway != "" {
		return false
	}
	facility := strings.TrimSpace(input.Station.Facility)
	if _, departed := m.cleared(ctx, input); departed || facility == "" {
		return false
	}
	destination := ""
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found {
			destination = strip.DestinationICAO
		}
	}
	if strings.TrimSpace(destination) == "" && m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			destination = plan.Destination
		}
	}
	if !strings.EqualFold(strings.TrimSpace(destination), facility) {
		return false
	}
	published, err := m.stations.At(ctx, facility)
	if err != nil {
		return false
	}
	for _, station := range published {
		if station.Role == contract.RoleApproach && station.FrequencyHz == input.Station.FrequencyHz {
			return true
		}
	}
	return false
}
