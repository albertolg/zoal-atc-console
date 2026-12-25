package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure off this position's own field, on a channel a departure seat
// works too, belongs to that seat.
//
// Where a field publishes one radar channel, routing binds Departure to it
// beside Approach, and the cockpit merges both roles' calls into one menu with
// one button per label. If both offered "Check in", the button could reach the
// wrong role. Tower hands its departures to Departure, and this position takes
// them identified from Departure (departure.handoff), so it offers the pilot
// nothing to press until then.

// departureOfThisField reports that the aircraft departed this position's field
// for somewhere else, and that a departure seat works this position's channel.
func (m *Module) departureOfThisField(ctx context.Context, input contract.Input) bool {
	if m.stations == nil || input.Station.FrequencyHz == 0 {
		return false
	}
	facility := strings.TrimSpace(input.Station.Facility)
	origin, destination, local := m.journey(ctx, input)
	if local || !strings.EqualFold(origin, facility) {
		return false
	}
	if destination == "" || strings.EqualFold(destination, facility) {
		// Returning here, or with no stated destination: it is still an arrival
		// this position may sequence.
		return false
	}
	published, err := m.stations.At(ctx, facility)
	if err != nil {
		return false
	}
	for _, station := range published {
		if station.Role == contract.RoleDeparture && station.FrequencyHz == input.Station.FrequencyHz {
			return true
		}
	}
	return false
}

// journey is where the aircraft left from and is going: the clearance strip
// where there is one, which is the record every position after Delivery works
// from, and otherwise the plan the pilot filed. Local is a VFR strip going
// nowhere.
func (m *Module) journey(ctx context.Context, input contract.Input) (origin, destination string, local bool) {
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found {
			if !strip.IFR && strip.VFR == "local" {
				return "", "", true
			}
			return strings.TrimSpace(strip.Facility), strings.TrimSpace(strip.DestinationICAO), false
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			return strings.TrimSpace(plan.Origin), strings.TrimSpace(plan.Destination), false
		}
	}
	return "", "", false
}
