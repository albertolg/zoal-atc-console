package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// followRunwayChange amends an arrival this position cleared when the
// destination turns round to a runway it does not serve (#1237).
//
// A cleared arrival is kept, deliberately: re-choosing it from the runway in
// use at every report renamed it under the pilot (C62), and a change of
// runway is an amendment the controller says. This is that amendment. The
// arrival from the same entry point that serves the new runway is said with
// the reason, "runway change, cleared via the AKDK two echo arrival, landing
// south", and wants its readback; a descend-via stays one. Where the cleared
// arrival serves the new runway too there is nothing to fly differently and
// nothing is said, unless the descent was cleared with a runway transition
// that is now another. Where nothing from that entry serves it, the arrival
// is left as it is, and Approach takes the aircraft from its end.
//
// Only once the last arrival clearance is read back, and never once the
// aircraft is handed on. An arrival cleared before the runway was recorded
// has nothing to measure against and is left alone.
func (m *Module) followRunwayChange(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Arrival == "" || state.ArrivalRunway == "" || state.handedOnBy(input.Station.ID) {
		return contract.Outcome{}, false, nil
	}
	if cleared := state.ArrivalClearance; cleared != nil && !cleared.ReadBack {
		return contract.Outcome{}, false, nil
	}
	procedure, field, filed, _ := m.assignedArrival(ctx, input)
	if !filed || !strings.EqualFold(procedure.Ident, state.Arrival) {
		return contract.Outcome{}, false, nil
	}
	runway, known := m.runwayInUse(ctx, input, field)
	if !known || contract.NormalizeRunway(runway) == contract.NormalizeRunway(state.ArrivalRunway) {
		return contract.Outcome{}, false, nil
	}
	next, serves := servingArrival(field, procedure, runway)
	if !serves {
		return contract.Outcome{}, false, nil
	}
	changed := next.Ident != procedure.Ident
	payload := arrivalCleared{
		Procedure: next.Ident, DestinationICAO: field.ICAO, Runway: runway,
		Transition: state.ArrivalTransition, Via: state.ArrivalVia, At: input.Since(),
	}
	var landing contract.Words
	if state.DescendVia {
		said := landingWords(field, next, runway, m.arrivalTransition(ctx, input, next))
		if said == "" && changed {
			said = landingFor(field, runway).In(contract.LanguageEnglish)
		}
		payload.DescendVia, payload.BottomFt, payload.Landing = true, state.DescendViaFt, said
		if said != "" && said != state.DescendViaLanding {
			landing = landingSaid(said)
		}
	} else if changed {
		landing = landingFor(field, runway)
	}
	if !changed && landing == nil {
		// The same arrival flown the same way: the runway is recorded and
		// the pilot has nothing to brief.
		rec.Add(eventArrivalCleared, payload)
		return contract.Outcome{}, false, nil
	}
	id := input.TransmissionID()
	words := runwayChangeArrivalWords(input.Flight.Callsign, next.Ident, state.DescendVia, landing)
	payload.ID, payload.Phrase = id, contract.PhraseOf(words)
	rec.Add(eventArrivalCleared, payload)
	said := runway
	if landing == nil {
		said = ""
	}
	elements := arrivalElements(next.Ident, "", said)
	if state.DescendVia {
		elements = descendViaElements(next.Ident, said)
	}
	outcome, err := rec.instruct(input, contract.CategoryClearance, words, elements,
		readbacks.Arm(id, input.Since()))
	return outcome, true, err
}

// runwayChangeArrivalWords is an arrival amended for a runway change: "AC21,
// runway change, descend via the IMEBA nine arrival, landing east."
func runwayChangeArrivalWords(callsign, procedure string, descendVia bool, landing contract.Words) contract.Words {
	clearance := line("cleared_via_arrival", "procedure", spokenProcedure(procedure))
	if descendVia {
		clearance = line("descend_via_arrival", "procedure", spokenProcedure(procedure))
	}
	if landing != nil {
		clearance = joined(", ", clearance, landing)
	}
	return address(callsign, then(joined(", ", line("runway_change"), clearance), "."))
}
