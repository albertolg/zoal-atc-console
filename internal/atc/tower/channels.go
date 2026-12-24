package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// channelFor is the frequency this console will actually answer on for a role
// at this field.
//
// The first published position and not "the only one", which is the rule this
// replaced. A field publishing several used to get no frequency at all, on the
// argument that naming the wrong one is worse than naming none — and that is
// true where a facility really works several sectors and this console might
// pick the wrong one. It does not. Routing resolves an inbound call to the
// first position published for a role, so the console staffs exactly one
// frequency per role per field and every other one is silence.
//
// Toronto publishes two Tower positions and three Ground. A pilot told "contact
// Tower" with no number at a field like that picks one, and has a fifty-fifty
// chance of picking the one nothing is listening on — which is what happened,
// and what this is for. Sending a pilot to the frequency this console answers
// on is the only answer that is true about this console.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) (contract.FrequencyHz, int) {
	if m.stations == nil || input.Station.Facility == "" {
		return 0, 0
	}
	// A departure goes to the frequency its clearance named. The pilot has it
	// written down and set on the second radio, and out of Montreal Tower sent
	// AC21 to 124.65 after Delivery had cleared it with 120.425: two positions,
	// each answered by where the aircraft was when it was asked. It is used
	// only while it is still one of this field's departure positions.
	if role == contract.RoleDeparture {
		if channel := m.clearedDepartureFrequency(ctx, input); channel != 0 {
			return channel, 1
		}
	}
	// The field's own answer first, where it publishes several positions for
	// this role and its names say which part of the aerodrome each one works.
	// A pilot sent to the sector that has them is the only answer that is both
	// a real frequency and the right one; everything below is what to say when
	// nothing published distinguishes them.
	if station, found := contract.WorkingPosition(ctx, m.sectors, input.Station.Facility, role, input.World.Ownship); found {
		return station.FrequencyHz, 1
	}
	positions := contract.PositionsFor(ctx, m.stations, input.Station.Facility, role)
	if len(positions) == 0 {
		return 0, 0
	}
	// The first, because routing answers the first.
	return positions[0].FrequencyHz, len(positions)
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
