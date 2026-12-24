package center

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival for an aircraft that filed none.
//
// Sydney to Sanya, CCA858 filed "… DONDA DCT LENKO DCT": no arrival, into a
// field publishing twenty-five of them from three entry points. This position
// said nothing about the route, descended the aircraft on a plain level, and
// handed it to Approach at fifty miles still pointed at the middle of the
// airport. A centre does not leave that to the terminal. FAA JO 7110.65 4-7-1
// clears an arrival via a STAR and its transition where one is appropriate,
// and lets one be assigned in lieu of the route filed (AIM 5-4-1: a pilot who
// will not fly one says "NO STAR" in remarks, and nothing here can see
// remarks). ICAO's standard arrival clearance carries the designator too.
//
// Which one is a choice and this position makes it the way a sector does: an
// arrival that serves the runway the field is landing on, joined at the entry
// point that costs the aircraft fewest miles off the line it is already flying
// to the field. The route to it is "direct": "cleared direct DABUK, DABU one A
// arrival, landing east". Nothing is chosen where the runway in use is not
// known, because an arrival is chosen for a runway; nothing is chosen where
// every entry point is a long way round, because then vectors from the
// terminal are the shorter answer; and nothing changes once it is said, because
// a second name for the same arrival in the next transmission is C62.

// unfiledDetourMostNM is the most an assigned arrival may add to the miles the
// aircraft would fly straight to the field. Past it the arrival is a long way
// round, and the terminal controller's vectors are the better route in.
const unfiledDetourMostNM = 40.0

// unfiledEntryLeastNM is how far ahead of the aircraft an entry point must be
// to be cleared direct to: a point the aircraft is about to reach is one it
// cannot turn for.
const unfiledEntryLeastNM = 15.0

// routedArrival is an arrival this position chose for an aircraft that filed
// none: the procedure, the transition it is joined by, and the fix the
// aircraft is cleared direct to.
type routedArrival struct {
	procedure  contract.Procedure
	transition string
	entry      string
}

// routedUnfiled is the arrival this position assigns this aircraft, where its
// route names none of its destination's.
func (m *Module) routedUnfiled(ctx context.Context, input contract.Input) (routedArrival, contract.Airport, bool) {
	_, field, onRoute := m.filedArrival(ctx, input)
	if onRoute {
		return routedArrival{}, field, false
	}
	routed, assigned := m.unfiledArrival(ctx, input, field)
	return routed, field, assigned
}

// unfiledArrival is the arrival assigned to an aircraft whose route names none
// of its destination's: the one already cleared, where this position or the
// centre before it said one, or else the one chosen now.
func (m *Module) unfiledArrival(ctx context.Context, input contract.Input, field contract.Airport) (routedArrival, bool) {
	if field.ICAO == "" {
		return routedArrival{}, false
	}
	if cleared := clearedRecord(ctx); cleared.ident != "" {
		for _, procedure := range field.Procedures {
			if procedure.Kind == contract.ProcedureSTAR && strings.EqualFold(procedure.Ident, cleared.ident) {
				entry := cleared.via
				if entry == "" {
					entry = firstFix(procedure.Path("", cleared.transition))
				}
				return routedArrival{procedure: procedure, transition: cleared.transition, entry: entry}, true
			}
		}
		// A record naming something this field does not publish is about some
		// other arrival.
		return routedArrival{}, false
	}
	return m.chooseArrival(ctx, input, field)
}

// chooseArrival is the arrival serving the runway in use whose entry point
// costs the aircraft fewest miles, or none.
func (m *Module) chooseArrival(ctx context.Context, input contract.Input, field contract.Airport) (routedArrival, bool) {
	if m.fixes == nil || (field.LatitudeDeg == 0 && field.LongitudeDeg == 0) {
		return routedArrival{}, false
	}
	runway, known := m.runwayInUse(ctx, input, field)
	if !known {
		return routedArrival{}, false
	}
	ownship := input.World.Ownship
	if ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0 {
		return routedArrival{}, false
	}
	ownshipPosition := ownship.Position()
	straightNM := ownshipPosition.DistanceNM(field.Position())
	placed := map[string]*contract.Fix{}
	place := func(ident string) (contract.Fix, bool) {
		if fix, seen := placed[ident]; seen {
			if fix == nil {
				return contract.Fix{}, false
			}
			return *fix, true
		}
		fix, found, err := m.fixes.Fix(ctx, ident, field.LatitudeDeg, field.LongitudeDeg)
		if err != nil || !found {
			placed[ident] = nil
			return contract.Fix{}, false
		}
		placed[ident] = &fix
		return fix, true
	}
	var best routedArrival
	bestDetour := math.Inf(1)
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSTAR || len(procedure.Segments) == 0 || !procedure.Serves(runway) {
			continue
		}
		// Each enroute transition is a way on, and the common route is one
		// more where the arrival begins without a transition.
		ways := append([]string{""}, procedure.Transitions...)
		for _, transition := range ways {
			legs := procedure.Path(runway, transition)
			if transition != "" && !beginsWith(procedure, transition) {
				continue
			}
			entry := firstFix(legs)
			if entry == "" || leadsWithVectors(legs) {
				continue
			}
			fix, found := place(entry)
			if !found {
				continue
			}
			ownshipPosition := ownship.Position()
			toEntryNM := ownshipPosition.DistanceNM(fix.Position())
			fixPosition := fix.Position()
			fromEntryNM := fixPosition.DistanceNM(field.Position())
			if toEntryNM < unfiledEntryLeastNM || fromEntryNM >= straightNM {
				// Behind the aircraft, beside it, or about to be passed.
				continue
			}
			detour := toEntryNM + fromEntryNM - straightNM
			if detour > unfiledDetourMostNM {
				continue
			}
			candidate := routedArrival{procedure: procedure, transition: transition, entry: entry}
			if detour < bestDetour-0.5 || (math.Abs(detour-bestDetour) <= 0.5 && preferred(candidate, best, runway)) {
				best, bestDetour = candidate, detour
			}
		}
	}
	return best, best.procedure.Ident != ""
}

// preferred breaks a tie between two ways in that cost the same: an arrival
// naming the runway before one serving every runway, then the common route
// before a transition onto it, then the name, so the choice is the same every
// time it is asked.
func preferred(candidate, incumbent routedArrival, runway string) bool {
	if incumbent.procedure.Ident == "" {
		return true
	}
	if a, b := namesRunway(candidate.procedure, runway), namesRunway(incumbent.procedure, runway); a != b {
		return a
	}
	if a, b := candidate.transition == "", incumbent.transition == ""; a != b {
		return a
	}
	if candidate.procedure.Ident != incumbent.procedure.Ident {
		return candidate.procedure.Ident < incumbent.procedure.Ident
	}
	return candidate.transition < incumbent.transition
}

// beginsWith is a procedure publishing this enroute transition as a segment of
// its own, so a path through it starts there rather than at the common route.
func beginsWith(procedure contract.Procedure, transition string) bool {
	for _, segment := range procedure.Segments {
		if segment.Kind == contract.SegmentEnroute && strings.EqualFold(segment.Transition, transition) {
			return true
		}
	}
	return false
}

// firstFix is the first fix a path is flown to.
func firstFix(legs []contract.ProcedureLeg) string {
	for _, leg := range legs {
		if leg.Fix != "" {
			return leg.Fix
		}
	}
	return ""
}

// leadsWithVectors is a path whose first leg is flown on a heading: an
// arrival that begins "on vectors" is not one an aircraft is cleared direct
// onto.
func leadsWithVectors(legs []contract.ProcedureLeg) bool {
	return len(legs) > 0 && legs[0].Vectored()
}

// routedArrivalWords is the route to an arrival the aircraft did not file:
// direct to its entry point, the arrival, its transition where it is joined
// by one, and the runway it was chosen for (FAA JO 7110.65 4-7-1). A Canadian
// controller amends a route as "recleared".
func routedArrivalWords(callsign string, routed routedArrival, field contract.Airport, runway string, canadian bool) contract.Words {
	verb := line("cleared_word")
	if canadian {
		verb = line("recleared_word")
	}
	parts := []contract.Words{line("routed_arrival", "verb", verb, "fix", spokenFix(routed.entry),
		"procedure", spokenProcedure(routed.procedure.Ident))}
	if routed.transition != "" && !strings.EqualFold(routed.transition, routed.entry) {
		parts = append(parts, line("named_transition", "name", routed.transition))
	}
	if runway != "" {
		parts = append(parts, landingFor(field, runway))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}
