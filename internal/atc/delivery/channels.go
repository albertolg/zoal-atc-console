package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// runwayDepartureFrequency is the departure frequency the field publishes for
// the runway in use, or zero unless it is the frequency of one of the field's
// own departure positions.
//
// A field with several departure positions can assign one to each runway flow.
// The clearance has to name that one, so that it matches the frequency Tower
// hands the aircraft off to.
func (m *Module) runwayDepartureFrequency(ctx context.Context, input contract.Input) contract.FrequencyHz {
	if m.configuration == nil || m.stations == nil || input.Station.Facility == "" {
		return 0
	}
	inUse, known, err := m.configuration.InUse(ctx, input.Station.Facility, contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, contract.DepartureQuery(input)))
	if err != nil || !known || inUse.DepartureFrequencyHz == 0 {
		return 0
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return 0
	}
	for _, station := range stations {
		if station.Role == contract.RoleDeparture && station.FrequencyHz == inUse.DepartureFrequencyHz {
			return inUse.DepartureFrequencyHz
		}
	}
	return 0
}

// channelFor is what a role transmits on at this field, or zero where the field
// publishes nothing for it.
//
// Where the field publishes several frequencies for one role and nothing says
// which part of the aerodrome each works, it is the first. Any of them is safe
// to give: routing resolves the station from the frequency the aircraft is
// tuned to, and one controller per role works the flight on all of them.
//
// FAA 7110.65 3-9-3 a.1 lets the departure frequency be omitted where the
// assigned SID publishes it. CIFP records carry no frequency, so this console
// cannot tell when that applies and always names it.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) contract.FrequencyHz {
	channel, _ := m.positionsFor(ctx, input, role)
	return channel
}

func (m *Module) positionsFor(ctx context.Context, input contract.Input, role contract.Role) (contract.FrequencyHz, int) {
	if m.stations == nil || input.Station.Facility == "" {
		return 0, 0
	}
	// Prefer the position whose published name says it works the part of the
	// aerodrome the aircraft is on.
	if station, found := contract.WorkingPosition(ctx, m.sectors, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility, Role: role, At: input.World.Ownship}); found {
		return station.FrequencyHz, 1
	}
	// Otherwise the first published channel. The count is of distinct
	// frequencies rather than positions, because a field may publish one
	// frequency several times. Zero means the field does not publish the role.
	var channel contract.FrequencyHz
	distinct := make(map[contract.FrequencyHz]struct{}, 2)
	for _, station := range contract.PositionsFor(ctx, m.stations, input.Station.Facility, role) {
		distinct[station.FrequencyHz] = struct{}{}
		if channel == 0 {
			channel = station.FrequencyHz
		}
	}
	return channel, len(distinct)
}
