package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Direct to a fix.
//
// A direct clears the aircraft straight to a point further along the route it
// already has, and nothing else about the clearance changes (FAA JO 7110.65
// 4-2-5: "cleared direct (fix)", with no "rest of route unchanged" because the
// point is on the route already issued).
//
// The words depend on the country. NAV CANADA's RNAV Phraseology Guide says
// "proceed direct (waypoint)" and, for a point on an arrival, "proceed direct
// (waypoint) rejoin STAR". A US controller says "cleared direct (fix)".
//
// Only a point on the cleared route and ahead of the aircraft is given: the
// route on the strip and the filed arrival's fixes. A point off the route is a
// reroute that needs the other sectors it crosses, and one behind the aircraft
// is a turn around. Neither is this position's to give alone, so both are
// "unable".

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
		// that repeats around the world is the one on this route. Anything that
		// is not a fix, such as an airway, a procedure or a speed and level, is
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
				return m.rejoinArrival(ctx, rec, state, input, points[i])
			}
			level, clears := m.directOver(ctx, state, input, requested, state.DescendVia)
			if !clears {
				return refuseDirectOverGround(rec, input, requested)
			}
			if m.directBlocked(ctx, state, input, points[i], level) {
				return refuseDirectForTraffic(rec, input, requested)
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
	rec.Add(eventDirectCleared, directCleared{Fix: point.ident, ID: input.TransmissionID(), Phrase: contract.PhraseOf(words),
		At: input.Since(), Elements: elements})
	return rec.instruct(input, contract.CategoryClearance, words, elements,
		append(timers, readbacks.Arm(input.TransmissionID(), input.Since()))...)
}

// refuseDirectOverGround refuses a direct because of the ground under it, and
// says so: nothing on the pilot's chart would tell them.
func refuseDirectOverGround(rec *recorder, input contract.Input, fix string) (contract.Outcome, error) {
	rec.Add(eventDirectRefused, directRefused{Fix: fix, Reason: string(heldByTerrain)})
	return rec.speak(input, contract.CategoryAdvisory,
		address(input.Flight.Callsign, line("unable_direct_terrain", "fix", spokenFix(fix))))
}

// directBlocked reports traffic in the way of a direct, at the level said with it
// where there is one.
func (m *Module) directBlocked(ctx context.Context, state State, input contract.Input, point routePoint, levelFt int) bool {
	if levelFt > 0 {
		state.Assigned, state.DescendVia = &Assignment{AltitudeFt: levelFt}, false
	}
	_, blocked := m.turnBackBlocked(ctx, state, input, point)
	return blocked
}

// refuseDirectForTraffic refuses a direct because of the traffic it would meet.
func refuseDirectForTraffic(rec *recorder, input contract.Input, fix string) (contract.Outcome, error) {
	rec.Add(eventDirectRefused, directRefused{Fix: fix, Reason: string(heldByTraffic)})
	return rec.speak(input, contract.CategoryAdvisory,
		address(input.Flight.Callsign, line("unable_direct_traffic", "fix", spokenFix(fix))))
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
// A pilot asking to resume the arrival may name no fix. A controller puts the
// aircraft back on at one: "proceed direct (fix), descend via the (arrival)"
// (FAA JO 7110.65 4-5-7).
func (m *Module) arrivalFixAhead(ctx context.Context, input contract.Input) (routePoint, bool) {
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return routePoint{}, false
	}
	for i := next; i < len(points); i++ {
		if points[i].arrival {
			return points[i], true
		}
	}
	return routePoint{}, false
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
func (m *Module) rejoinArrival(ctx context.Context, rec *recorder, state State, input contract.Input, point routePoint) (contract.Outcome, error) {
	id, fix := input.TransmissionID(), point.ident
	level, clears := m.directOver(ctx, state, input, fix, true)
	if !clears {
		return refuseDirectOverGround(rec, input, fix)
	}
	flown := state
	flown.DescendVia = true
	if m.directBlocked(ctx, flown, input, point, level) {
		return refuseDirectForTraffic(rec, input, fix)
	}
	if level > 0 {
		words, elements, timers := m.withLevel(rec, state, input, level,
			directWords(input.Flight.Callsign, fix, true, canadian(input)), []contract.Element{contract.DirectTo(fix)})
		rec.Add(eventDirectCleared, directCleared{Fix: fix, ID: id, Phrase: contract.PhraseOf(words), Rejoins: true,
			At: input.Since(), Elements: elements})
		return rec.instruct(input, contract.CategoryClearance, words, elements, append(timers, readbacks.Arm(id, input.Since()))...)
	}
	words := rejoinArrivalWords(input.Flight.Callsign, fix, state.Arrival, state.DescendViaLanding, canadian(input))
	elements := append([]contract.Element{contract.DirectTo(fix)},
		descendViaElements(state.Arrival, saidRunway(state.DescendViaLanding, state.ArrivalRunway))...)
	rec.Add(eventDirectCleared, directCleared{Fix: fix, ID: id, Phrase: contract.PhraseOf(words),
		At: input.Since(), Elements: elements})
	rec.Add(eventArrivalCleared, arrivalCleared{
		Procedure: state.Arrival, DescendVia: true, BottomFt: state.DescendViaFt,
		Landing: state.DescendViaLanding, ID: id, Phrase: contract.PhraseOf(words), Resumes: true,
		At: input.Since(), Elements: elements,
	})
	timers := []contract.TimerChange{readbacks.Arm(id, input.Since())}
	if state.Assigned != nil && !state.Assigned.ReadBack {
		timers = append(timers, readbacks.Cancel(state.Assigned.ID))
	}
	return rec.instruct(input, contract.CategoryClearance, words, elements, timers...)
}

// arrivalPath is the route an arrival flies, for knowing where along it the
// aircraft is.
//
// Many arrivals are published as one runway transition and nothing else, and
// have no path at all for a runway they do not serve or when no runway is
// known. The lateral route is taken to be the same whichever runway it was
// published for, so where the runway in use gives nothing, it is the path for
// the first runway the procedure serves that has one.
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
