package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Direct to a fix.
//
// Out of CYUL on the way to Vienna the pilot asked Montreal Center twice for
// "direct ANTEG", the first fix on the filed route, and was answered from the
// answer sheet both times because Center had no act for it (C33). A direct is
// the commonest route amendment there is: the aircraft is cleared straight to a
// point further along the route it already has, and nothing else about the
// clearance changes (FAA JO 7110.65 4-2-5: "cleared direct (fix)", with no
// "rest of route unchanged" because the point is on the route already issued).
//
// The words depend on where the aircraft is, by the national rule this console
// follows. NAV CANADA's RNAV Phraseology Guide says "proceed direct (waypoint)"
// and, for a point on an arrival, "proceed direct (waypoint) rejoin STAR". A US
// controller says "cleared direct (fix)".
//
// Only a point on the route the aircraft was cleared, and ahead of it, is given:
// the route on the strip and the filed arrival's fixes. A point off the route
// is a reroute that needs the other sectors it crosses, and one behind the
// aircraft is a turn around; neither is this position's to give alone, so both
// are "unable".

// routePoint is one named point on the route the aircraft is flying, placed.
type routePoint struct {
	ident string
	// arrival is a point on the filed arrival rather than the route string.
	arrival bool
	// Where the point is, as placed along the route.
	latitude, longitude float64
}

// routeAhead is the filed route as placed points, then the filed arrival's
// fixes, and the index of the first point the aircraft has still to fly to.
// found is false where there is no strip or no way to place a fix.
func (m *Module) routeAhead(ctx context.Context, input contract.Input) ([]routePoint, int, bool) {
	if m.fixes == nil {
		return nil, 0, false
	}
	_, route, filed := m.filed(ctx, input)
	if !filed {
		return nil, 0, false
	}
	ownship := input.World.Ownship
	var points []routePoint
	var placed []placedLeg
	latitude, longitude := ownship.LatitudeDeg, ownship.LongitudeDeg
	add := func(ident string, arrival bool) {
		ident = strings.ToUpper(strings.TrimSpace(ident))
		if ident == "" || ident == "DCT" {
			return
		}
		if n := len(points); n > 0 && points[n-1].ident == ident {
			return
		}
		// Each fix is placed near the one before it, so a short navaid ident
		// that repeats around the world is the one on this route. Anything
		// that is not a fix — an airway, a procedure, a speed and level — is
		// not found and is passed over.
		fix, found, err := m.fixes.Fix(ctx, ident, latitude, longitude)
		if err != nil || !found {
			return
		}
		latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
		points = append(points, routePoint{ident: ident, arrival: arrival,
			latitude: fix.LatitudeDeg, longitude: fix.LongitudeDeg})
		placed = append(placed, placedLeg{leg: contract.ProcedureLeg{Fix: ident},
			latitude: fix.LatitudeDeg, longitude: fix.LongitudeDeg})
	}
	for _, name := range routeWords(route) {
		add(name, false)
	}
	if procedure, field, filed := m.arrival(ctx, input); filed {
		runway, _ := m.runwayInUse(ctx, input, field)
		for _, leg := range arrivalPath(procedure, runway, m.arrivalTransition(ctx, input, procedure)) {
			if leg.Vectored() {
				break
			}
			add(leg.Fix, true)
		}
	}
	if len(points) == 0 {
		return nil, 0, false
	}
	return points, notYetPassed(ownship, placed), true
}

// routeWords is the filed route's words in the order they are flown.
func routeWords(route string) []string {
	return strings.FieldsFunc(strings.ToUpper(route), func(char rune) bool {
		return char == ' ' || char == '.' || char == '/' || char == ',' ||
			char == '\t' || char == '\n'
	})
}

// direct is a pilot asking to go direct to a fix.
func (m *Module) direct(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.IdentifiedBy != input.Station.ID {
		// Not this position's aircraft yet. The call is answered as the
		// check-in it also is, and the direct is asked for again once the
		// aircraft is identified here.
		return m.identify(ctx, rec, state, input, judged)
	}
	if state.handedOnBy(input.Station.ID) && state.Handoff != "" {
		// Sent on already: the route is the next controller's to amend.
		return m.sayHandoffAgain(ctx, rec, state, input, false)
	}
	requested := strings.ToUpper(strings.Join(strings.Fields(judged.Slot("fix")), ""))
	if input.Transcript != nil {
		if spelled := spelledFix(input.Transcript.Text); spelled != "" {
			// The pilot spelled it: the letters are theirs, not the model's.
			requested = spelled
		}
	}
	if requested == "" {
		if state.ViaCancelled && state.Arrival != "" {
			// "Request heading one six zero, back to arrival": off the
			// arrival around weather and asking to rejoin it, with no fix
			// named. The next fix on it ahead is where it is rejoined.
			if fix, found := m.arrivalFixAhead(ctx, input); found {
				return m.rejoinArrival(ctx, rec, state, input, fix)
			}
		}
		if state.OnVector != nil {
			// "Request resume own navigation" from an aircraft on a vector:
			// back to the route, or told why not yet.
			outcome, _, err := m.resumeRoute(ctx, rec, state, input, true)
			return outcome, err
		}
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(callsign))
	}
	points, next, found := m.routeAhead(ctx, input)
	if found {
		for i := next; i < len(points); i++ {
			if points[i].ident != requested {
				continue
			}
			if state.ViaCancelled && points[i].arrival && state.Arrival != "" {
				return m.rejoinArrival(ctx, rec, state, input, requested)
			}
			level, clears := m.directOver(ctx, state, input, requested, state.DescendVia)
			if !clears {
				return refuseDirectOverGround(rec, input, requested)
			}
			return m.sendDirect(rec, state, input, points[i], level)
		}
	}
	rec.Add(eventDirectRefused, directRefused{Fix: requested})
	return rec.speak(input, contract.CategoryAdvisory, unableDirectWords(callsign, requested))
}

// sendDirect clears the aircraft direct to a point on its route, with the level
// the ground on the way asks for where it asks for one.
func (m *Module) sendDirect(rec *recorder, state State, input contract.Input, point routePoint, levelFt int) (contract.Outcome, error) {
	words, elements, timers := m.withLevel(rec, state, input, levelFt,
		directWords(input.Flight.Callsign, point.ident, point.arrival, canadian(input)),
		[]contract.Element{contract.DirectTo(point.ident)})
	rec.Add(eventDirectCleared, directCleared{Fix: point.ident, ID: input.TransmissionID(), Phrase: contract.PhraseOf(words)})
	return rec.instruct(input, contract.CategoryClearance, words, elements,
		append(timers, readbacks.Arm(input.TransmissionID(), input.Since()))...)
}

// refuseDirectOverGround is a direct the pilot asked for and the ground does not
// allow, said with the reason: there is nothing on their chart to tell them.
func refuseDirectOverGround(rec *recorder, input contract.Input, fix string) (contract.Outcome, error) {
	rec.Add(eventDirectRefused, directRefused{Fix: fix, Reason: string(heldByTerrain)})
	return rec.speak(input, contract.CategoryAdvisory,
		address(input.Flight.Callsign, line("unable_direct_terrain", "fix", spokenFix(fix))))
}

// canadian reports a position in Canada. A centre's facility is its ICAO
// location indicator, and an airport's is too, and the first letter of one is
// the State that assigned it (ICAO Doc 7910): C is Canada.
func canadian(input contract.Input) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(input.Station.Facility)), "C")
}

// directWords is the clearance direct to a fix on the route.
func directWords(callsign, fix string, arrival, canadian bool) contract.Words {
	if canadian {
		if arrival {
			return address(callsign, then(line("proceed_direct_rejoin", "fix", spokenFix(fix)), "."))
		}
		return address(callsign, then(line("proceed_direct", "fix", spokenFix(fix)), "."))
	}
	return address(callsign, line("cleared_direct", "fix", spokenFix(fix)))
}

// unableDirectWords refuses a direct this position cannot give.
func unableDirectWords(callsign, fix string) contract.Words {
	return address(callsign, line("unable_direct", "fix", spokenFix(fix)))
}

// arrivalFixAhead is the first fix on the filed arrival the aircraft has still
// to fly to: where an aircraft that left it is put back onto it.
//
// Into Punta Cana ACA252 deviated off the POKE2B around weather, and then
// asked "request heading 160, back to arrival" and "heading 160, continue
// descending via standard arrival procedure". With no fix named there was no
// act for either, and both were stood by and then asked "say your request"
// (C90). A controller puts it back on at a fix: "proceed direct (fix), descend
// via the (arrival)" (FAA JO 7110.65 4-5-7).
func (m *Module) arrivalFixAhead(ctx context.Context, input contract.Input) (string, bool) {
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return "", false
	}
	for i := next; i < len(points); i++ {
		if points[i].arrival {
			return points[i].ident, true
		}
	}
	return "", false
}

// saidRunway is runway where the landing words said one, and nothing where
// none was said.
func saidRunway(landing, runway string) string {
	if landing == "" {
		return ""
	}
	return runway
}

// rejoinArrival puts an aircraft that deviated off its arrival back onto it at
// a fix on it, with the arrival's altitudes. One transmission and one
// readback: the direct and the descend-via are said, and confirmed, together.
//
// Where the ground on the way to the fix is above the altitude the arrival has
// there, the direct comes with a level instead, and the altitudes once the
// aircraft is past it (descendVia).
func (m *Module) rejoinArrival(ctx context.Context, rec *recorder, state State, input contract.Input, fix string) (contract.Outcome, error) {
	id := input.TransmissionID()
	level, clears := m.directOver(ctx, state, input, fix, true)
	if !clears {
		return refuseDirectOverGround(rec, input, fix)
	}
	if level > 0 {
		words, elements, timers := m.withLevel(rec, state, input, level,
			directWords(input.Flight.Callsign, fix, true, canadian(input)), []contract.Element{contract.DirectTo(fix)})
		rec.Add(eventDirectCleared, directCleared{Fix: fix, ID: id, Phrase: contract.PhraseOf(words), Rejoins: true})
		return rec.instruct(input, contract.CategoryClearance, words, elements, append(timers, readbacks.Arm(id, input.Since()))...)
	}
	words := rejoinArrivalWords(input.Flight.Callsign, fix, state.Arrival, state.DescendViaLanding, canadian(input))
	rec.Add(eventDirectCleared, directCleared{Fix: fix, ID: id, Phrase: contract.PhraseOf(words)})
	rec.Add(eventArrivalCleared, arrivalCleared{
		Procedure: state.Arrival, DescendVia: true, BottomFt: state.DescendViaFt,
		Landing: state.DescendViaLanding, ID: id, Phrase: contract.PhraseOf(words), Resumes: true,
	})
	timers := []contract.TimerChange{readbacks.Arm(id, input.Since())}
	if state.Assigned != nil && !state.Assigned.ReadBack {
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	return rec.instruct(input, contract.CategoryClearance, words,
		append([]contract.Element{contract.DirectTo(fix)}, descendViaElements(state.Arrival, saidRunway(state.DescendViaLanding, state.ArrivalRunway))...), timers...)
}

// arrivalPath is the route an arrival flies, for knowing where along it the
// aircraft is.
//
// A great many arrivals are published as one runway transition and nothing
// else: Singapore's ELAL1B is ELALO, KANLA, KILOT, PIBAP, PASPU, NYLON, filed
// under RW20B. Asked for a runway it does not serve — the field landing 02, or
// no runway known — it has no path at all, and the route this position
// measured progress along ended at ELALO. AC21, 33 miles past it, was told
// "when able proceed direct ELALO" (C70). The lateral route is the same
// whichever runway it was published for, so where the runway in use gives
// nothing, it is the route the procedure publishes for a runway it serves.
func arrivalPath(procedure contract.Procedure, runway, transition string) []contract.ProcedureLeg {
	if legs := procedure.Path(runway, transition); len(legs) > 0 {
		return legs
	}
	for _, served := range procedure.Runways {
		if legs := procedure.Path(served, transition); len(legs) > 0 {
			return legs
		}
	}
	return nil
}
