package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// runwayDepartureFrequency is the departure frequency the field publishes for
// the runway in use, where it publishes one and it is one of the field's own
// departure positions.
//
// Out of Montreal on 25 October the clearance said "departure frequency one two
// zero point four two five" and Tower, after takeoff from 06L, said "contact
// Departure one two four point six five". Both had asked which of Montreal's
// two departure positions works an aircraft where it is, once at the gate and
// once airborne off the end of 06L, and got different answers. The field had
// already said: its 06 flow departs on 124.65 and its 24 flow on 120.425. A
// clearance names the frequency for the runway it is flown off, and Tower hands
// off to the one the clearance named.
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

// channelFor is what a role transmits on at this field.
//
// Where the field publishes several genuinely different frequencies for one
// role it is the first of them, which is a reversal of D3 taken at the user's
// direction after flying it, and the reason is a fact about this console rather
// than about the book.
//
// Routing assigns a transcript by the frequency the pilot keyed up on, and
// `Directory.Resolve` resolves a role's station against the frequency the
// aircraft is tuned to. One Ground module answers on Toronto's 121.900, 121.650
// and 119.100 alike. There is no wrong one to be sent to — a pilot given any of
// the three is worked normally, and a pilot given none is the only one who has
// to go and find the number. The old rule protected against picking the wrong
// controller, and this console has one controller per role per flight.
//
// 3-9-3 a.1 lets the departure frequency be omitted where an assigned SID
// publishes it, which is how a real Toronto clearance manages; the CIFP records
// carry no frequency, so this console cannot tell a chart that prints it from
// one that does not, and the pilot it was betting on having the chart did not
// have it.
//
// Tower already names the first published and Ground already falls back to
// whoever owns the sky, so this is the position that was the odd one out.
func (m *Module) channelFor(ctx context.Context, input contract.Input, role contract.Role) contract.FrequencyHz {
	channel, _ := m.positionsFor(ctx, input, role)
	return channel
}

func (m *Module) positionsFor(ctx context.Context, input contract.Input, role contract.Role) (contract.FrequencyHz, int) {
	if m.stations == nil || input.Station.Facility == "" {
		return 0, 0
	}
	// The field's own answer first, where it publishes several positions for
	// this role and its names say which part of the aerodrome each one works.
	// A pilot sent to the sector that has them is the only answer that is both
	// a real frequency and the right one; everything below is what to say when
	// nothing published distinguishes them.
	if station, found := contract.WorkingPosition(ctx, m.sectors, input.Station.Facility, role, input.World.Ownship); found {
		return station.FrequencyHz, 1
	}
	// The first published channel, and how many distinct ones there were.
	//
	// The count is still distinct frequencies rather than positions, because
	// the two are different facts and callers ask this one to find out whether
	// the field publishes the role at all. CYOW publishes its tower more than
	// once and every entry says 118.8; a field that names one number three
	// times has published one position as far as a pilot is concerned.
	//
	// Nothing published for the role at all still answers nothing, and that is
	// the case worth keeping: a field with no Ground position has nobody to
	// send the aircraft to, which is not the same as having several.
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
