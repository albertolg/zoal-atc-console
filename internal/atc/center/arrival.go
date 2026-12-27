package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Clearing an arrival, and which facility it goes to afterwards.
//
// The arrival procedure is a route clearance: the pilot filed it, the
// destination publishes it, and it covers the published track and altitudes
// down to where the terminal controller takes over.
//
// The handoff that follows goes to the approach control the destination
// publishes, unlike every other handoff here, which follows the published
// boundary. The airspace file has no terminal volume over some fields, going
// from the tower straight to the centre, and a boundary-driven handoff there
// would skip the approach controller that sequences the arrival. This mirrors
// departures, which Tower hands to Departure by coordination.

// arrivalRangeNM is how close an aircraft has to be to its destination before
// it is cleared for the arrival. Real facilities transfer arrivals at a
// boundary or at a point in a letter of agreement, and this dataset publishes
// neither. A hundred and fifty miles is about where a jet begins its descent
// from the flight levels.
const arrivalRangeNM = 150

// approachRangeNM is how close to the field the terminal facility takes the
// aircraft. Outside it the centre keeps them.
const approachRangeNM = 50

// towerRangeNM is where a centre that is also the approach controller hands an
// arrival to the tower: on final, about where an approach controller would.
const towerRangeNM = 20

// arrival is the procedure this aircraft filed into its destination, and the
// destination itself.
//
// Both come from the strip, because the route on the strip is the one that was
// cleared. The arrival is one named in the filed route and published at the
// field, or an unfiled one this position assigns (unfiled_arrival.go); nothing
// is guessed.
func (m *Module) arrival(ctx context.Context, input contract.Input) (contract.Procedure, contract.Airport, bool) {
	procedure, field, filed, _ := m.assignedArrival(ctx, input)
	return procedure, field, filed
}

// assignedArrival is the arrival this position clears the aircraft for: the
// one it filed, unless that one does not serve the runway the destination is
// using, in which case the arrival from the same entry point that does.
//
// A centre assigns the arrival that serves the destination's runway
// configuration, which it knows from the field's information and from the
// terminal facility it hands arrivals to. An arrival to the wrong end would
// leave Approach to turn the aircraft round at the bottom of it. A STAR is
// named for its entry point plus a number and a letter (ICAO Annex 11, Appendix
// 3), so two arrivals from the same point share the name before them.
//
// The last result reports that the arrival is not the one filed.
func (m *Module) assignedArrival(ctx context.Context, input contract.Input) (contract.Procedure, contract.Airport, bool, bool) {
	filed, field, found := m.filedArrival(ctx, input)
	if !found {
		// Nothing filed: the arrival this position assigns instead, where the
		// destination publishes one that fits (unfiled_arrival.go).
		if routed, assigned := m.unfiledArrival(ctx, input, field); assigned {
			return routed.procedure, field, true, true
		}
		return filed, field, false, false
	}
	if cleared, ok := clearedArrival(ctx, field, filed); ok {
		// Already cleared via an arrival, by this position or by the centre
		// that handed the aircraft over. That is the one it is flying, and
		// every later transmission names the same one even if the runway in use
		// changes: a change of runway is an amendment the controller says
		// (runway_change.go).
		return cleared, field, true, cleared.Ident != filed.Ident
	}
	runway, known := m.runwayInUse(ctx, input, field)
	if !known {
		return filed, field, true, false
	}
	best, found := servingArrival(field, filed, runway)
	if !found {
		// Nothing from that point serves it. The filed one is still where the
		// aircraft is going, and Approach takes it from its end.
		return filed, field, true, false
	}
	return best, field, true, best.Ident != filed.Ident
}

// servingArrival is from, where it serves the runway, and otherwise the
// arrival from the same entry point that does: one naming the runway before
// one serving every runway, then the first by name. Nothing where none does.
func servingArrival(field contract.Airport, from contract.Procedure, runway string) (contract.Procedure, bool) {
	if from.AllRunways || len(from.Runways) == 0 || from.Serves(runway) {
		return from, true
	}
	entry := arrivalEntry(from.Ident)
	if entry == "" {
		return contract.Procedure{}, false
	}
	var best contract.Procedure
	for _, candidate := range field.Procedures {
		if candidate.Kind != contract.ProcedureSTAR || candidate.Ident == from.Ident ||
			arrivalEntry(candidate.Ident) != entry || !candidate.Serves(runway) {
			continue
		}
		if best.Ident == "" || namesRunway(candidate, runway) && !namesRunway(best, runway) ||
			namesRunway(candidate, runway) == namesRunway(best, runway) && candidate.Ident < best.Ident {
			best = candidate
		}
	}
	return best, best.Ident != ""
}

// namesRunway is an arrival publishing a transition for this runway end by
// name, rather than for every runway.
func namesRunway(procedure contract.Procedure, runway string) bool {
	if procedure.AllRunways {
		return false
	}
	for _, end := range procedure.Runways {
		if contract.NormalizeRunway(end) == contract.NormalizeRunway(runway) {
			return true
		}
	}
	return false
}

// arrivalEntry is the name an arrival takes from its entry point: the
// designator without the number and letter after it. "AKDK6K" is "AKDK".
func arrivalEntry(ident string) string {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	for index := len(ident) - 1; index >= 0; index-- {
		if ident[index] >= '0' && ident[index] <= '9' {
			if index == 0 {
				return ""
			}
			return ident[:index]
		}
	}
	return ""
}

// filedArrival is the arrival the strip names, as the destination publishes it.
func (m *Module) filedArrival(ctx context.Context, input contract.Input) (contract.Procedure, contract.Airport, bool) {
	if m.airports == nil {
		return contract.Procedure{}, contract.Airport{}, false
	}
	destination, route, filed := m.filed(ctx, input)
	if !filed {
		return contract.Procedure{}, contract.Airport{}, false
	}
	field, found, err := m.airports.Airport(ctx, destination)
	if err != nil || !found {
		return contract.Procedure{}, contract.Airport{}, false
	}
	named := routeNames(route)
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSTAR {
			continue
		}
		if named[strings.ToUpper(strings.TrimSpace(procedure.Ident))] {
			return procedure, field, true
		}
	}
	return contract.Procedure{}, field, false
}

// routeNames is the filed route broken into the words it is made of. It is used
// only to test whether a name appears in the route.
func routeNames(route string) map[string]bool {
	fields := strings.FieldsFunc(strings.ToUpper(route), func(char rune) bool {
		return char == ' ' || char == '.' || char == '/' || char == ',' ||
			char == '\t' || char == '\n'
	})
	names := make(map[string]bool, len(fields))
	for _, field := range fields {
		names[field] = true
	}
	return names
}

// clearArrival clears the aircraft for its arrival, once, when it is close
// enough and this position has not already said it.
func (m *Module) clearArrival(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Arrival != "" || state.handedOnBy(input.Station.ID) {
		return contract.Outcome{}, false, nil
	}
	if routed, field, assigned := m.routedUnfiled(ctx, input); assigned {
		// Not filed: the route to it is said first, whatever it publishes,
		// and its altitudes after (unfiled_arrival.go).
		if !within(input.World.Ownship, field, arrivalRangeNM) {
			return contract.Outcome{}, false, nil
		}
		runway, _ := m.runwayInUse(ctx, input, field)
		level, clears := m.directOver(ctx, state, input, routed.entry, false)
		if !clears {
			// High ground between here and the entry point: the aircraft stays
			// on its own route, and the next report asks again (terrain.go).
			return contract.Outcome{}, false, nil
		}
		words, elements, timers := m.withLevel(rec, state, input, level,
			routedArrivalWords(input.Flight.Callsign, routed, field, runway, canadian(input)),
			arrivalElements(routed.procedure.Ident, "", runway))
		rec.Add(eventArrivalCleared, arrivalCleared{
			Procedure: routed.procedure.Ident, DestinationICAO: field.ICAO, Runway: runway,
			Transition: routed.transition, Via: routed.entry,
			ID: input.TransmissionID(), Phrase: contract.PhraseOf(words), At: input.Since(), Elements: elements,
		})
		outcome, err := rec.instruct(input, contract.CategoryClearance, words, elements,
			append(timers, readbacks.Arm(input.TransmissionID(), input.Since()))...)
		return outcome, true, err
	}
	if _, planned := m.planArrival(ctx, input); planned {
		// An arrival with published restrictions is cleared once, with them,
		// where the descent has to start (descend_via.go).
		return contract.Outcome{}, false, nil
	}
	procedure, field, filed, amended := m.assignedArrival(ctx, input)
	if !filed {
		return contract.Outcome{}, false, nil
	}
	if !within(input.World.Ownship, field, arrivalRangeNM) {
		return contract.Outcome{}, false, nil
	}
	words := arrivalWords(input.Flight.Callsign, procedure.Ident)
	runway, known := m.runwayInUse(ctx, input, field)
	if amended && known {
		words = amendedArrivalWords(input.Flight.Callsign, procedure.Ident, field, runway)
	}
	said := ""
	if amended && known {
		said = runway
	}
	elements := arrivalElements(procedure.Ident, "", said)
	rec.Add(eventArrivalCleared, arrivalCleared{
		Procedure: procedure.Ident, DestinationICAO: field.ICAO, Runway: runway,
		ID: input.TransmissionID(), Phrase: contract.PhraseOf(words), At: input.Since(), Elements: elements,
	})
	outcome, err := rec.instruct(input, contract.CategoryClearance, words, elements,
		readbacks.Arm(input.TransmissionID(), input.Since()))
	return outcome, true, err
}

type clearedArrivalKey struct{}

// withClearedArrival carries the arrival this position's record says the
// aircraft was cleared via into the decision, so that every question about the
// arrival asked while deciding is answered from the clearance rather than
// chosen again.
//
// The transition and the entry point go with it for an arrival the aircraft
// did not file, because nothing in its route says how it joins one.
func withClearedArrival(ctx context.Context, ident string, joined ...string) context.Context {
	if ident == "" {
		return ctx
	}
	record := clearedRecordOf{ident: ident}
	if len(joined) > 0 {
		record.transition = joined[0]
	}
	if len(joined) > 1 {
		record.via = joined[1]
	}
	return context.WithValue(ctx, clearedArrivalKey{}, record)
}

// clearedRecordOf is the arrival on this position's record.
type clearedRecordOf struct {
	ident, transition, via string
}

// clearedRecord is the arrival on the record carried into this decision.
func clearedRecord(ctx context.Context) clearedRecordOf {
	record, _ := ctx.Value(clearedArrivalKey{}).(clearedRecordOf)
	return record
}

// clearedArrival is the arrival the aircraft was cleared via, where it is
// one of the destination's published arrivals from the same entry point as
// the one filed. Anything else is a record about some other arrival and is
// not this one's.
func clearedArrival(ctx context.Context, field contract.Airport, filed contract.Procedure) (contract.Procedure, bool) {
	ident := clearedRecord(ctx).ident
	if ident == "" {
		return contract.Procedure{}, false
	}
	if strings.EqualFold(ident, filed.Ident) {
		return filed, true
	}
	if entry := arrivalEntry(filed.Ident); entry == "" || arrivalEntry(ident) != entry {
		return contract.Procedure{}, false
	}
	for _, candidate := range field.Procedures {
		if candidate.Kind == contract.ProcedureSTAR && strings.EqualFold(candidate.Ident, ident) {
			return candidate, true
		}
	}
	return contract.Procedure{}, false
}
