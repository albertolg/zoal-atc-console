package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// channelFor is the frequency this console will answer on for a role at this
// field, and how many positions the field publishes for the role.
//
// Where a field publishes several, routing resolves an inbound call to the
// first, so that is the only one the console staffs and the one a pilot must be
// sent to. Naming no frequency would leave the pilot to pick one nothing is
// listening on.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) (contract.FrequencyHz, int) {
	return m.channelOf(ctx, input, contract.SectorQuery{Flight: input.Flight.ID, Facility: input.Station.Facility, Role: role, At: input.World.Ownship})
}

// channelOf is channelFor for a whole query, which a go-around marks as one.
func (m *Module) channelOf(ctx context.Context, input contract.Input, query contract.SectorQuery) (contract.FrequencyHz, int) {
	role := query.Role
	if m.stations == nil || input.Station.Facility == "" {
		return 0, 0
	}
	// A departure goes to the frequency its clearance named, which the pilot
	// already has written down, while that is still one of this field's
	// departure positions. Handed over now, it goes to another where that one
	// is far busier: the clearance was given long before anybody could tell.
	if role == contract.RoleDeparture {
		if channel := m.clearedDepartureFrequency(ctx, input); channel != 0 {
			if query.Handoff {
				query.Cleared = channel
				if station, found := contract.WorkingPosition(ctx, m.sectors, query); found {
					return station.FrequencyHz, 1
				}
			}
			return channel, 1
		}
	}
	// Next, the position whose published sector covers the aircraft, where the
	// field publishes several and their names distinguish them.
	if station, found := contract.WorkingPosition(ctx, m.sectors, query); found {
		return station.FrequencyHz, 1
	}
	positions := contract.PositionsFor(ctx, m.stations, input.Station.Facility, role)
	if len(positions) == 0 {
		return 0, 0
	}
	// Routing answers the first.
	return positions[0].FrequencyHz, len(positions)
}

// departureChannel is the departure frequency to tell this pilot: the one the handoff
// named once there has been one, which need not be the one in the clearance.
func (m *Module) departureChannel(ctx context.Context, state State, input contract.Input) contract.FrequencyHz {
	if state.HandedTo == string(contract.RoleDeparture) && state.HandedToHz != 0 {
		return state.HandedToHz
	}
	channel, _ := m.channelFor(ctx, input, contract.RoleDeparture)
	return channel
}

// clearedDepartureFrequency is the departure frequency on the aircraft's strip,
// when this field issued the strip and still publishes a departure position on
// that frequency.
func (m *Module) clearedDepartureFrequency(ctx context.Context, input contract.Input) contract.FrequencyHz {
	if m.strips == nil {
		return 0
	}
	strip, found, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !found || !strip.IssuedFrom(input.Station.Facility) || strip.DepartureFrequencyHz == 0 {
		return 0
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return 0
	}
	for _, station := range stations {
		if station.Role == contract.RoleDeparture && station.FrequencyHz == strip.DepartureFrequencyHz {
			return strip.DepartureFrequencyHz
		}
	}
	return 0
}

// lender is the Ground position that handed this aircraft over to cross, while
// it is still one of this field's positions for the role on a channel.
func (m *Module) lender(ctx context.Context, state State, input contract.Input, role contract.Role) (contract.StationView, bool) {
	if role != contract.RoleGround || state.Crossing == nil || state.Crossing.Lender == "" ||
		m.stations == nil || input.Station.Facility == "" {
		return contract.StationView{}, false
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, station := range stations {
		if station.ID == state.Crossing.Lender && station.Role == role && station.FrequencyHz != 0 {
			return station, true
		}
	}
	return contract.StationView{}, false
}
