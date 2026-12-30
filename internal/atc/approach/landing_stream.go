package approach

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The instrument approach, expected in visual conditions.
//
// A visual is not cleared within finalGapNM of another arrival to the runway
// (visualHeld). Behind a stream of them one told to expect the visual is turned on to the
// ILS anyway, after four calls about a field and traffic to look for. So at a field
// landing on parallels, behind such a stream, the ILS is what an arrival is told to expect. One that reports
// the field without being asked, or asks for the visual, is given it as anywhere else.

// streamAhead is how many arrivals ahead to one runway make a stream. In two simulated days
// at O'Hare 2 of 111 with this many ahead at their first call were cleared for the visual,
// and 13 of 142 with fewer.
const streamAhead = 3

// ApproachBriefed is which of the two an arrival in visual conditions was told to expect
// to a runway. It is not told the other because the arrivals ahead become more or fewer.
type ApproachBriefed struct {
	Runway     string `json:"runway"`
	Instrument bool   `json:"instrument,omitempty"`
}

// brief is visualExpected for an arrival about to be told, and records the answer.
func (m *Module) brief(ctx context.Context, rec *recorder, state State, input contract.Input, field contract.Airport, runway string) bool {
	if !m.visualWeather(ctx, input, field) {
		return false
	}
	visual := !m.streamed(ctx, state, input, runway)
	if told := (ApproachBriefed{Runway: runway, Instrument: !visual}); state.Briefed == nil || *state.Briefed != told {
		rec.Add(eventApproachBriefed, told)
	}
	return visual
}

// streamed reports an arrival to expect the ILS for the stream ahead of it.
func (m *Module) streamed(ctx context.Context, state State, input contract.Input, runway string) bool {
	if state.FieldInSight {
		return false
	}
	if told := state.Briefed; told != nil && sameRunway(told.Runway, runway) {
		return told.Instrument
	}
	procedure, runway, expecting := m.expectedFor(ctx, state, input, runway)
	if !expecting || procedure.Approach != contract.ApproachILS || curvedFinal(procedure) {
		return false
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	return drawn && m.landingOnParallels(ctx, input, f) && m.arrivalsAhead(ctx, input, f) >= streamAhead
}

// landingOnParallels reports the field landing on this runway and on one beside it.
func (m *Module) landingOnParallels(ctx context.Context, input contract.Input, f final) bool {
	if m.inUse == nil || m.surfaces == nil {
		return false
	}
	surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility)
	if err != nil || !found {
		return false
	}
	use, known, err := m.inUse.InUse(ctx, input.Station.Facility, contract.ArrivalQuery(input))
	if err != nil || !known {
		return false
	}
	own, beside := false, false
	for _, landing := range use.Arrivals {
		own = own || sameRunway(landing, f.runway)
		for _, end := range parallelEnds(surface, f) {
			beside = beside || sameRunway(landing, end.Ident)
		}
	}
	return own && beside
}

// arrivalsAhead is how many arrivals the field gives this runway have fewer miles to it
// than this one.
func (m *Module) arrivalsAhead(ctx context.Context, input contract.Input, f final) int {
	own, ahead := f.ownMiles(input.World.Ownship), 0
	for _, other := range m.sequence(ctx, input, f) {
		if other.miles < own && m.landingOn(ctx, input, other.track) == f.runway {
			ahead++
		}
	}
	return ahead
}
