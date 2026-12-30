package runwayinuse

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// pickUse is the use of the named flow an aircraft is given for what it is
// doing. The candidates are the flow's uses for the operation, on runways the
// field has; of those, the ones its class may use, and of those the ones its
// procedure serves, and of those the one it planned, each narrowing only where
// something is left.
//
// A departure takes the nearest threshold, for the shortest taxi, until its SID says
// which side it goes to (onItsSide), or it is shared out for want of one (shared); an
// arrival is
// spread across them by its flight ID and, on parallels, the side it comes from
// (forArrival), which keep it on one runway however it moves. An aircraft with
// neither takes the flow's first. It finds nothing for a query about the field,
// or a flow with no use for the operation.
//
// avoided is the ends to leave out, where that leaves one its class may use. Nil
// leaves out none.
//
// comesFrom is where an arrival filed to come from, asked for only when there is
// a choice of runway left. Nil says nothing.
func pickUse(airport *navdata.Airport, flowName string, query contract.RunwayQuery, class string,
	avoided func(end string) bool, comesFrom func() (geo.Point, bool)) (navdata.FlowRule, bool) {
	if query.Operation == contract.RunwayForField || flowName == "" {
		return navdata.FlowRule{}, false
	}
	thresholds := thresholdsOf(airport)
	candidates := usesFor(airport, flowName, query, class, avoided)
	switch {
	case len(candidates) == 0:
		return navdata.FlowRule{}, false
	case query.Operation == contract.RunwayDeparture && query.Position != nil:
		best, bestMeters := candidates[0], math.Inf(1)
		for _, rule := range candidates {
			if meters := query.Position.SurfaceMeters(thresholds[contract.NormalizeRunway(rule.Runway)]); meters < bestMeters {
				best, bestMeters = rule, meters
			}
		}
		return best, true
	case query.Operation == contract.RunwayArrival && query.FlightID != "":
		return forArrival(airport, candidates, query.FlightID, comesFrom), true
	}
	return candidates[0], true
}

// usesFor is the uses of the named flow left to an aircraft, before one is picked.
func usesFor(airport *navdata.Airport, flowName string, query contract.RunwayQuery, class string,
	avoided func(end string) bool) []navdata.FlowRule {
	thresholds := thresholdsOf(airport)
	var candidates []navdata.FlowRule
	for _, flow := range airport.Flows {
		if flow.Name != flowName {
			continue
		}
		for _, rule := range flow.Runways {
			if _, exists := thresholds[contract.NormalizeRunway(rule.Runway)]; exists && usedFor(rule, string(query.Operation)) {
				candidates = append(candidates, rule)
			}
		}
	}
	narrow := func(keep func(navdata.FlowRule) bool) {
		var kept []navdata.FlowRule
		for _, rule := range candidates {
			if keep(rule) {
				kept = append(kept, rule)
			}
		}
		if len(kept) > 0 {
			candidates = kept
		}
	}
	if class != "" {
		narrow(func(rule navdata.FlowRule) bool {
			if len(rule.Classes) == 0 {
				return true
			}
			for _, allowed := range rule.Classes {
				if strings.EqualFold(strings.TrimSpace(allowed), class) {
					return true
				}
			}
			return false
		})
	}
	if avoided != nil {
		narrow(func(rule navdata.FlowRule) bool { return !avoided(rule.Runway) })
	}
	if name := strings.TrimSpace(query.Procedure); name != "" {
		for _, procedure := range airport.Procedures {
			if !strings.EqualFold(procedure.Ident, name) {
				continue
			}
			narrow(func(rule navdata.FlowRule) bool { return procedure.Serves(rule.Runway) })
			break
		}
	}
	if planned := contract.NormalizeRunway(airport.Surface.CurrentRunway(query.Runway)); planned != "" {
		narrow(func(rule navdata.FlowRule) bool { return contract.NormalizeRunway(rule.Runway) == planned })
	}
	return candidates
}

// thresholdsOf is where each runway end of a field is.
func thresholdsOf(airport *navdata.Airport) map[string]geo.Point {
	thresholds := map[string]geo.Point{}
	for _, runway := range airport.Surface.Runways {
		for _, end := range runway.Ends {
			thresholds[contract.NormalizeRunway(end.Ident)] = geo.At(end.LatitudeDeg, end.LongitudeDeg)
		}
	}
	return thresholds
}

// landedOn is every end the named flow lands on that the field has.
func landedOn(airport *navdata.Airport, flowName string) []string {
	if flowName == "" {
		return nil
	}
	var ends []string
	for _, flow := range airport.Flows {
		if flow.Name != flowName {
			continue
		}
		for _, rule := range flow.Runways {
			if _, exists := airport.Surface.FindRunway(rule.Runway); exists &&
				usedFor(rule, string(contract.RunwayArrival)) && !slices.Contains(ends, rule.Runway) {
				ends = append(ends, rule.Runway)
			}
		}
	}
	return ends
}

// namedFor is every end the named flow uses for jets, which is what a broadcast names. At
// Dallas the flow also has runways for light aircraft, and a crew listening for its own
// runway would be told those first.
func namedFor(airport *navdata.Airport, flowName string, operation contract.RunwayOperation) []string {
	if flowName == "" {
		return nil
	}
	var ends []string
	for _, rule := range usesFor(airport, flowName, contract.RunwayQuery{Operation: operation}, "jets", nil) {
		if !slices.Contains(ends, rule.Runway) {
			ends = append(ends, rule.Runway)
		}
	}
	return ends
}

// usedFor is whether a flow's runway use is for the operation.
func usedFor(rule navdata.FlowRule, operation string) bool {
	for _, op := range rule.Operations {
		if strings.EqualFold(strings.TrimSpace(op), operation) {
			return true
		}
	}
	return false
}

// AircraftClasses says what an aircraft type is to a flow's runway uses,
// in apt.dat's words: heavy for a heavy or super wake category, then jets,
// turboprops, props or helos by its engine. Empty where neither is known.
func AircraftClasses(wake contract.WakeCategories, sizes contract.AircraftSizes) func(context.Context, string) string {
	return func(ctx context.Context, designator string) string {
		if wake != nil {
			if category, found := wake.WakeCategory(ctx, designator); found &&
				(category == contract.WakeHeavy || category == contract.WakeSuper) {
				return "heavy"
			}
		}
		if sizes == nil {
			return ""
		}
		size, found := sizes.AircraftSize(ctx, designator)
		if !found {
			return ""
		}
		switch size.Engine {
		case "jet":
			return "jets"
		case "turboprop":
			return "turboprops"
		case "piston":
			return "props"
		case "helicopter", "turboshaft":
			return "helos"
		}
		return ""
	}
}

// departureFrequency is the frequency the chosen flow publishes for its
// departures: the first runway use in it that departs and names one, then any
// use of the chosen runway that names one. A flow may land on one runway and
// depart another, so the departing use comes first whichever end was chosen.
func departureFrequency(flows []navdata.Flow, name, runway string) contract.FrequencyHz {
	for _, flow := range flows {
		if flow.Name != name || name == "" {
			continue
		}
		for _, rule := range flow.Runways {
			if rule.FrequencyHz == 0 {
				continue
			}
			for _, operation := range rule.Operations {
				if strings.EqualFold(strings.TrimSpace(operation), "departures") {
					return rule.FrequencyHz
				}
			}
		}
		for _, rule := range flow.Runways {
			if rule.FrequencyHz != 0 && contract.NormalizeRunway(rule.Runway) == contract.NormalizeRunway(runway) {
				return rule.FrequencyHz
			}
		}
	}
	return 0
}
