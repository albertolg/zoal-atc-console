package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure identified as it leaves the runway, and what that leaves out of
// "radar contact".
//
// FAA JO 7110.65 5-3-2 identifies a departing aircraft by its target within a
// mile of the takeoff runway end, at a field whose tower gives notice of each
// departure. Tower's handoff is that notice, and the reports that follow it are
// the target. Position information need not be given for an aircraft identified
// so (5-3-6). The rule is about where the aircraft was identified, not where it
// is when it calls. The United Kingdom's CAP 493 says the same (Section 1
// Chapter 6, 3B and Table 3).

// runwayEndNM is how near the takeoff runway end a departure has to be seen.
// A mile in the order is a nautical mile (1-2-1).
const runwayEndNM = 1.0

// seenDeparting is the target of a departure observed within a mile of the end
// of its takeoff runway.
type seenDeparting struct {
	Runway string `json:"runway"`
}

// watchDeparture records the first report of an aircraft Tower has handed up,
// and that has not called yet, within a mile of its runway's end. It says
// nothing.
func (m *Module) watchDeparture(ctx context.Context, rec *recorder, state State, input contract.Input) {
	facility := input.Station.Facility
	// One identified at another field is still to be identified at this one.
	identified := state.Identified && strings.EqualFold(state.Facility, facility)
	if identified || state.SeenDeparting || state.HandedTo != "" || !state.leftFrom(facility) {
		return
	}
	if m.overRunwayEnd(ctx, input, state.DepartureRunway) {
		rec.Add(eventSeenDeparting, seenDeparting{Runway: state.DepartureRunway})
	}
}

// leftFrom reports whether Tower handed this aircraft up from the field named.
func (s *State) leftFrom(facility string) bool {
	return s.DepartureField != "" && strings.EqualFold(s.DepartureField, facility)
}

// overRunwayEnd reports whether the aircraft is in the air within a mile of
// where the runway ends for an aircraft taking off on it.
func (m *Module) overRunwayEnd(ctx context.Context, input contract.Input, runway string) bool {
	ownship := input.World.Ownship
	at := ownship.Position()
	if ownship.OnGround || !at.Usable() {
		return false
	}
	surface, issue := contract.SurfaceOf(ctx, m.surfaces, input.Station)
	if issue != "" {
		return false
	}
	pavement, found := surface.FindRunway(runway)
	if !found {
		return false
	}
	start, found := pavement.End(runway)
	if !found {
		return false
	}
	for _, end := range pavement.Ends {
		position := end.Position()
		if end.Ident != start.Ident && position.Usable() && position.DistanceNM(at) <= runwayEndNM {
			return true
		}
	}
	return false
}

// positionLeftOut reports whether "radar contact" goes without the aircraft's
// position: it was seen departing this field, and the state's order asks for no
// position then. Elsewhere, Canada and the ICAO states included, that has
// not been verified and the position is still given (docs/departure.md P67).
func positionLeftOut(state State, field contract.Airport, facility string) bool {
	if !state.SeenDeparting || !state.leftFrom(facility) {
		return false
	}
	switch field.Standard() {
	case contract.StandardFAA, contract.StandardUK:
		return true
	default:
		return false
	}
}
