package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure off this position's own field, on a channel a departure seat
// works too, is that seat's.
//
// Where a field publishes one radar channel, routing binds Departure to it
// beside Approach, and the cockpit is offered both roles' calls on it as one
// menu with one button per label. Both offered "Check in", so the button was
// whichever role's menu had arrived last. Out of Seville on 30 November
// MML101 was handed by the tower to Seville Departure, pressed "Check in" and
// reached Approach instead, which identified it as passing through, gave it
// no climb above flight level two four zero and never handed it on, while
// Departure waited for a call that had already been made. The tower hands its
// departures to Departure; this position takes them identified from Departure
// when Departure is done with them (departure.handoff), and offers the pilot
// nothing to press until then.

// departureOfThisField reports that the aircraft departed this position's
// field for somewhere else, and that a
// departure seat works this position's channel.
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
		// Coming back here, or going nowhere it said: it is still an arrival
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
