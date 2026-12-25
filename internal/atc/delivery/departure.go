package delivery

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Choosing the departure procedure for a clearance.
//
// FAA and Canadian procedure both assign the published SID and its transition.
// This file chooses them and leaves phraseology to the facility profile. Under
// the FAA order the SID's leg types decide between "climb via" and an explicit
// altitude. In Canada, naming the SID includes its published climb and altitude
// unless ATC amends them, so the requested cruise must not be given as an
// initial altitude there.
//
// FAA 7110.65 3-9-3 a.1 lets the departure frequency be omitted when it is
// published on the assigned SID. This console names it whenever it knows it.

// departure is the procedure this aircraft is being cleared out on, or a zero
// Procedure.
//
// The second return is its transition and the third the runway it is flown off.
// The last is why there is no procedure, recorded so an operator can see which
// reason applied.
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
		// Without a runway there is nothing to match a procedure to.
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

	// Several serve the runway, so the filed route decides. An explicit
	// procedure identifier comes first, because several procedures can share one
	// transition.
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
	// The filed route names only the ends of its airways, and a departure may
	// join one partway along. The planner's navlog lists every point the route
	// passes, so it can match a departure that ends on one of them.
	if joining, transition, found := joinsNavlog(serving, inUse.Runway, filed.Fixes); found {
		return joining, transition, inUse.Runway, ""
	}
	// The route names neither a procedure nor a transition, so assign the
	// departure that takes the aircraft toward it (4-3-2 c).
	if nearest, found := m.towardRoute(ctx, field, inUse.Runway, serving, route); found {
		return nearest, "", inUse.Runway, ""
	}
	// 4-3-2 c.4(a) issues the filed route where no SID is established for it.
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

// towardRoute is the departure, of those serving the runway, whose path reaches
// the filed route soonest: the track miles from the field along the procedure's
// fixes to its last one, and from there to the route's first fix.
//
// A facility's real assignments come from letters of agreement this console
// does not have, and the shortest way to the route approximates them.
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
			// A procedure publishing no fix is a radar vector departure. It can go
			// in any direction, so it is the fallback where every published path
			// goes the wrong way.
			vectors, hasVectors = procedure, true
			continue
		}
		if away && hasVectorDeparture(serving, runway) {
			// The first fix lies away from the route, and a radar vector departure
			// is available instead.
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
// or nothing. Transitions are named for the fixes they end at, and only whole
// words match: a route through ANCOL does not join a transition called ANC.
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

// routeFixes is the set of words in the filed route, airways included.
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

// withinRightAngle reports two bearings less than ninety degrees apart.
func withinRightAngle(a, b float64) bool {
	difference := math.Mod(math.Abs(a-b), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference < 90
}
