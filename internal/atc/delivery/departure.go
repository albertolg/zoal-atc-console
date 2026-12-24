package delivery

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The departure procedure, which is the element this clearance never had.
//
// Both FAA and Canadian procedure assign the published SID and its transition;
// this file chooses that route element and leaves phraseology to the facility
// profile. Under the FAA order, the SID's leg type decides between "climb via"
// and an explicit maintain altitude. Under Canadian procedure, naming the SID
// incorporates its published runway-specific climb and altitude unless ATC
// explicitly amends them. Treating requested cruise as Toronto's initial
// altitude crosses those two systems and is unsafe.
//
// The departure frequency follows. 3-9-3 a.1 requires it and "may be omitted if
// a SID has been or will be assigned and the departure control frequency is
// published on the SID" — which is how a real Toronto clearance gets away
// without naming one of the field's two departure sectors. The exemption is
// what covers a field this console cannot name a single position for; where it
// can name one, it says it, because including it is never wrong and omitting it
// is only sometimes right.

// departure is the procedure this aircraft is being cleared out on, or nothing.
//
// The second return is its transition and the third the runway it is flown
// off. The last is why there is none, recorded rather than silent: a clearance
// that could have named a procedure and did not is a decision, and an operator
// asking which of the reasons applied should not have to guess.
func (m *Module) departure(ctx context.Context, field contract.Airport, input contract.Input, filed contract.FlightPlan) (contract.Procedure, string, string, string) {
	route := filed.Route
	if m.configuration == nil {
		return contract.Procedure{}, "", "", "no_runway_configuration_source"
	}
	departureQuery := contract.DepartureQuery(input)
	inUse, known, err := m.configuration.InUse(ctx, input.Station.Facility, departureQuery.Filed(filed, input.Station.Facility))
	if err != nil {
		return contract.Procedure{}, "", "", "runway_in_use_lookup_failed"
	}
	if !known {
		// A field with no authored flows and no reported weather is one the
		// console cannot choose a runway for, and a procedure serves a runway.
		return contract.Procedure{}, "", "", "no_runway_in_use"
	}

	serving := make([]contract.Procedure, 0, 4)
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSID || !procedure.Serves(inUse.Runway) {
			continue
		}
		serving = append(serving, procedure)
	}
	switch len(serving) {
	case 0:
		return contract.Procedure{}, "", "", "no_departure_procedure_for_" + inUse.Runway
	case 1:
		return serving[0], transitionFor(serving[0], route), inUse.Runway, ""
	}

	// Several. Which one an aircraft leaves on is the route it filed, and the
	// transition is where the procedure joins it.
	//
	// First take an explicit procedure identifier. Several Toronto departures
	// share the same enroute transition, so transition matching alone turns the
	// perfectly specific "DEDKI5 MIGLO" into two answers.
	fixes := routeFixes(route)
	named := make([]contract.Procedure, 0, 2)
	for _, procedure := range serving {
		if fixes[strings.ToUpper(strings.TrimSpace(procedure.Ident))] {
			named = append(named, procedure)
		}
	}
	if len(named) == 1 {
		return named[0], transitionFor(named[0], route), inUse.Runway, ""
	}
	if len(named) > 1 {
		return contract.Procedure{}, "", "", "several_departure_procedures_named_in_the_route"
	}

	matched := make([]contract.Procedure, 0, 2)
	transition := ""
	for _, procedure := range serving {
		if found := transitionFor(procedure, route); found != "" {
			matched = append(matched, procedure)
			transition = found
		}
	}
	if len(matched) == 1 {
		return matched[0], transition, inUse.Runway, ""
	}
	if len(matched) > 1 {
		return contract.Procedure{}, "", "", "several_departure_procedures_match_the_route"
	}
	// The route string names the airways' ends and not what lies along them,
	// and a departure usually ends on an airway. Out of Incheon in the south
	// flow, "DCT NOPIK Y697 AGAVO" names nothing the 15L departures publish:
	// NOPIK's own departures are flown off 33 and 34, and BINI3C ends at BINIL,
	// the next point on Y697 after NOPIK. Measured as the shortest way to
	// NOPIK, SEL1S — which turns east to the Seoul VORTAC for an aircraft bound
	// west to Chengdu — won (D61). The planner's navlog lists every point the
	// route passes, and the departure that ends on it is the one that joins it.
	if joining, transition, found := joinsNavlog(serving, inUse.Runway, filed.Fixes); found {
		return joining, transition, inUse.Runway, ""
	}
	// Nothing in the filed route names one of them or a transition any of them
	// publishes. A controller still assigns a departure, the one that takes
	// the aircraft toward its route (4-3-2 c: a SID is assigned where one is
	// established for the runway and the route).
	if nearest, found := m.towardRoute(ctx, field, inUse.Runway, serving, route); found {
		return nearest, "", inUse.Runway, ""
	}
	// 4-3-2 c.4(a) says the filed route where no SID is established for it,
	// which is what this becomes when the route cannot be placed either.
	return contract.Procedure{}, "", "", "no_departure_procedure_matches_the_route"
}

// joinsNavlog is the departure that ends on the filed route as the planner
// expanded it: one of its transitions, or the last fix of its path off this
// runway, is a point on the navlog. Where several do, the one joining the route
// soonest; two joining at the same point is no answer.
func joinsNavlog(serving []contract.Procedure, runway string, navlog []contract.Fix) (contract.Procedure, string, bool) {
	order := make(map[string]int, len(navlog))
	for i, point := range navlog {
		ident := strings.ToUpper(strings.TrimSpace(point.Ident))
		if _, seen := order[ident]; ident != "" && !seen {
			order[ident] = i
		}
	}
	if len(order) == 0 {
		return contract.Procedure{}, "", false
	}
	best, bestTransition, bestAt, tied := contract.Procedure{}, "", -1, false
	consider := func(procedure contract.Procedure, transition string, at int) {
		switch {
		case bestAt < 0 || at < bestAt:
			best, bestTransition, bestAt, tied = procedure, transition, at, false
		case at == bestAt && procedure.Ident != best.Ident:
			tied = true
		}
	}
	for _, procedure := range serving {
		for _, transition := range procedure.Transitions {
			if at, on := order[strings.ToUpper(strings.TrimSpace(transition))]; on {
				consider(procedure, transition, at)
			}
		}
		last := ""
		for _, leg := range procedure.Path(runway, "") {
			if leg.Fix != "" {
				last = leg.Fix
			}
		}
		if at, on := order[strings.ToUpper(strings.TrimSpace(last))]; last != "" && on {
			consider(procedure, "", at)
		}
	}
	if bestAt < 0 || tied {
		return contract.Procedure{}, "", false
	}
	return best, bestTransition, true
}

// towardRoute is the departure, of those serving the runway, whose path
// reaches the filed route soonest: the track miles from the field along the
// procedure's fixes to its last one, and from there to the route's first fix.
//
// Out of LaGuardia for Washington on 24 October the route was "DCT BIGGY Q75
// MXE CLIPR3". Five SIDs are published and none of them has a transition, so
// nothing in the route named one and the clearance carried no departure at
// all. Runway 13 is served by GLDMN8, NTHNS6 and TNNIS6, ending at GLDMN,
// ASALT and TNNIS; BIGGY is 54 miles southwest, and GLDMN8 is the shortest way
// there (about 61 miles against NTHNS6's 63; TNNIS6 turns northeast). What a
// facility actually assigns is written in its own letters of agreement, which
// this console does not have; the shortest way to the route is the
// assignment those agreements exist to make.
func (m *Module) towardRoute(ctx context.Context, field contract.Airport, runway string,
	serving []contract.Procedure, route string) (contract.Procedure, bool) {
	if m.fixes == nil {
		return contract.Procedure{}, false
	}
	target, placed := m.firstRouteFix(ctx, field, route)
	if !placed {
		return contract.Procedure{}, false
	}
	best, bestNM, found := contract.Procedure{}, 0.0, false
	fieldPosition := field.Position()
	routeBearing := fieldPosition.BearingTo(target.Position())
	var vectors contract.Procedure
	hasVectors := false
	for _, procedure := range serving {
		latitude, longitude, trackNM, anyFix := field.LatitudeDeg, field.LongitudeDeg, 0.0, false
		away := false
		for _, leg := range procedure.Path(runway, "") {
			if leg.Fix == "" {
				continue
			}
			fix, found, err := m.fixes.Fix(ctx, leg.Fix, latitude, longitude)
			if err != nil || !found {
				continue
			}
			if !anyFix && !withinRightAngle(fieldPosition.BearingTo(fix.Position()), routeBearing) {
				away = true
			}
			point := geo.At(latitude, longitude)
			trackNM += point.DistanceNM(fix.Position())
			latitude, longitude, anyFix = fix.LatitudeDeg, fix.LongitudeDeg, true
		}
		if !anyFix {
			// A procedure publishing no fix at all is a radar-vector
			// departure: it goes whichever way the aircraft is vectored, and
			// is the answer where every published path goes the wrong way.
			vectors, hasVectors = procedure, true
			continue
		}
		if away && hasVectorDeparture(serving, runway) {
			// Out of Thunder Bay ACA4418, filed west to GABOV, was cleared on
			// the LESIS4, whose first fix is 29 miles south-east, and vectored
			// toward it. CYQT1, the radar-vector departure off the same
			// runway, was never considered because it publishes no fix.
			continue
		}
		point := geo.At(latitude, longitude)
		trackNM += point.DistanceNM(target.Position())
		if !found || trackNM < bestNM {
			best, bestNM, found = procedure, trackNM, true
		}
	}
	if !found && hasVectors {
		return vectors, true
	}
	return best, found
}

// hasVectorDeparture reports a departure among these that publishes no fix off
// this runway: radar vectors, any direction.
func hasVectorDeparture(serving []contract.Procedure, runway string) bool {
	for _, procedure := range serving {
		fixed := false
		for _, leg := range procedure.Path(runway, "") {
			if leg.Fix != "" {
				fixed = true
				break
			}
		}
		if !fixed {
			return true
		}
	}
	return false
}

// firstRouteFix is the first word of the filed route that is a fix, placed
// nearest the field: "DCT BIGGY Q75" is BIGGY.
func (m *Module) firstRouteFix(ctx context.Context, field contract.Airport, route string) (contract.Fix, bool) {
	for word := range strings.FieldsSeq(strings.ToUpper(route)) {
		word, _, _ = strings.Cut(word, "/")
		if word == "" || word == "DCT" {
			continue
		}
		fix, found, err := m.fixes.Fix(ctx, word, field.LatitudeDeg, field.LongitudeDeg)
		if err == nil && found {
			return fix, true
		}
	}
	return contract.Fix{}, false
}

// transitionFor is the transition of this procedure that the filed route joins,
// or nothing.
//
// The route is the string the pilot filed and the transitions are named for the
// fixes they end at, so this is looking for one inside the other. Whole words
// only: a route through ANCOL does not join a transition called ANC.
func transitionFor(procedure contract.Procedure, route string) string {
	fixes := routeFixes(route)
	if len(fixes) == 0 {
		return ""
	}
	for _, transition := range procedure.Transitions {
		if fixes[strings.ToUpper(strings.TrimSpace(transition))] {
			return transition
		}
	}
	return ""
}

// routeFixes is the filed route broken into the names it is made of. Nothing
// here understands a route; it is looking for whether a word appears in one.
func routeFixes(route string) map[string]bool {
	fields := strings.FieldsFunc(strings.ToUpper(route), func(char rune) bool {
		return char == ' ' || char == '.' || char == '/' || char == ',' ||
			char == '\t' || char == '\n'
	})
	if len(fields) == 0 {
		return nil
	}
	fixes := make(map[string]bool, len(fields))
	for _, field := range fields {
		fixes[field] = true
	}
	return fixes
}

// withinRightAngle reports two bearings less than ninety degrees apart: a
// departure's first fix that is at least not behind the way the route goes.
func withinRightAngle(a, b float64) bool {
	difference := math.Mod(math.Abs(a-b), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference < 90
}
