package delivery

import (
	"context"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure procedure the pilot asked for (D66).
//
// Out of San Francisco a pilot holding a clearance on the SAHEY four asked for
// the SFO five and was told "unable, contact Ground": there was no act for the
// request, so the model called it somebody else's. Both halves of a pilot's say
// in this are in the order. 4-3-2 c assigns a SID, or the filed route "when ...
// the pilot has indicated that he/she does not wish to use a SID", and its note
// expects a pilot who does not want the SID issued, "or any other SID published
// for that location", to say so. 2-1-18 says how a request is answered:
// restated and approved, or "unable" with a reason when there is time to give
// one.
//
// The model only names what was said. Which procedure that is comes from the
// field's own published departures, and only a published identifier is ever
// spoken; whether it can be flown is decided here, against the runway in use
// and the route the pilot filed, which are the two facts a SID has to agree
// with. Granting one is an amended clearance (4-2-5), said the way the existing
// amendment is said, so the pilot hears the whole of what they now hold.

// Why a requested departure was not given. Recorded, so an operator can see
// which rule said no rather than only that something did.
const (
	refusedNotPublished    = "not_published"
	refusedNoRunwayInUse   = "no_runway_in_use"
	refusedNotOffRunway    = "not_off_runway_in_use"
	refusedNoSuchTransit   = "transition_not_published"
	refusedDoesNotJoin     = "does_not_join_route"
	refusedNotIFRClearance = "vfr_clearance_in_force"
)

// wantedDeparture is what the pilot asked to leave on, as the model heard it.
// Neither field is ever spoken.
type wantedDeparture struct {
	heard      string
	transition string
}

// departureWanted is the departure the pilot named in this transmission, from
// the act being answered or from one said in the same breath: "IFR to Tahoe,
// request the SFO five" may come back as a clearance request with a departure
// request behind it.
func departureWanted(heard hearing) (wantedDeparture, bool) {
	acts := append([]judgement{heard.primary()}, heard.Others...)
	for _, act := range acts {
		if act.Intent != intentDepartureRequest && act.Intent != intentClearanceRequest {
			continue
		}
		if named := act.Slot("departure"); named != "" {
			return wantedDeparture{heard: named, transition: act.Slot("transition")}, true
		}
	}
	return wantedDeparture{}, false
}

// departureRequested answers a pilot asking for a departure by name, or for
// none. asked says whether the same transmission also asked for a clearance,
// in which case a refusal is said in front of the clearance they get instead.
func (m *Module) departureRequested(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan,
	input contract.Input, judged judgement, wanted wantedDeparture, asked bool) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if strings.TrimSpace(wanted.heard) == "" {
		// They asked for a departure without its name reaching us. Asking for
		// it is the whole answer; picking one is the controller choosing for
		// them the one thing they wanted to choose.
		return rec.speak(input, contract.CategoryAdvisory, sayDepartureWords(callsign))
	}
	if state.Clearance != nil && state.Clearance.Rules == RulesVFR && !asked {
		// A departure procedure is part of an IFR clearance. A pilot departing
		// VFR who asks for one is asking for something else first, and which
		// rules they leave under is theirs to say.
		return m.refuseDeparture(ctx, rec, state, filed, input, judged, false,
			departureRequested{Refused: refusedNotIFRClearance, At: input.Since()}, "")
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return rec.noField(input, issue)
	}
	at := input.Since()

	if declinesSID(wanted.heard) {
		// 4-3-2 c: the route filed, when the pilot does not wish to use a SID.
		// Theirs to decide, so there is nothing to refuse.
		rec.Add(eventDepartureRequested, departureRequested{None: true, At: at})
		if standing := state.Clearance; standing != nil && standing.Rules == RulesIFR &&
			!standing.Void && standing.Departure == "" {
			rec.awaiting(input, pendingReadbackPrompt, nil)
			return rec.instruct(input, contract.CategoryClearance, readdress(callsign, standing.words()), standing.elements())
		}
		next := state
		next.Departure = &DepartureChoice{None: true, At: at}
		return m.clear(ctx, rec, next, filed, input, judged, RulesIFR)
	}

	procedure, found := publishedSID(field, wanted.heard)
	if !found {
		return m.refuseDeparture(ctx, rec, state, filed, input, judged, asked,
			departureRequested{Refused: refusedNotPublished, At: at}, "")
	}
	transition, runway, refusal := m.flyable(ctx, input, filed, procedure, wanted.transition)
	if refusal != "" {
		return m.refuseDeparture(ctx, rec, state, filed, input, judged, asked,
			departureRequested{Ident: procedure.Ident, Refused: refusal, At: at}, runway)
	}
	rec.Add(eventDepartureRequested, departureRequested{
		Ident: procedure.Ident, Transition: transition, At: at,
	})
	if standing := state.Clearance; standing != nil && standing.Rules == RulesIFR && !standing.Void &&
		standing.Departure == procedure.Ident && standing.DepartureTransition == transition {
		// The one they already have. Reading it to them again is the answer,
		// the same as a pilot asking again for the clearance they hold.
		rec.awaiting(input, pendingReadbackPrompt, nil)
		return rec.instruct(input, contract.CategoryClearance, readdress(callsign, standing.words()), standing.elements())
	}
	next := state
	next.Departure = &DepartureChoice{Ident: procedure.Ident, Transition: transition, At: at}
	return m.clear(ctx, rec, next, filed, input, judged, RulesIFR)
}

// refuseDeparture says "unable" with the reason (2-1-18). Whatever the
// aircraft holds stays exactly as it was, readback owed and all. When the pilot
// asked for a clearance in the same breath they get it, on the departure this
// controller would have assigned, with the refusal said first so they know
// before they start writing that it is not the one they asked for.
func (m *Module) refuseDeparture(ctx context.Context, rec *recorder, state State, filed contract.FlightPlan,
	input contract.Input, judged judgement, asked bool, refusal departureRequested, runway string) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	rec.Add(eventDepartureRequested, refusal)
	words := unableDepartureWords(refusal.Refused, refusal.Ident, runway)
	if asked {
		outcome, err := m.clear(ctx, rec, state, filed, input, judged, RulesIFR)
		if err != nil || outcome.Transmission == nil {
			return outcome, err
		}
		// The refusal goes in front of the clearance in both of the
		// languages it was said in.
		refused := address(callsign, then(words, "."))
		transmission := outcome.Transmission
		transmission.Text = refused.In(contract.LanguageEnglish) + " " +
			strings.TrimPrefix(transmission.Text, callsign+", ")
		if transmission.Spoken != "" {
			transmission.Spoken = refused.In(transmission.Language) + " " +
				strings.TrimPrefix(transmission.Spoken, callsign+", ")
		}
		return outcome, nil
	}
	if state.Clearance != nil {
		words = joined(", ", words, line("clearance_unchanged"))
	}
	return rec.speak(input, contract.CategoryAdvisory, address(callsign, then(words, ".")))
}

// departureFor is the departure this clearance is issued on: the pilot's own
// choice while it can still be flown, and otherwise the one this controller
// would assign. A choice that stopped being flyable — the field turned round
// since — falls back rather than standing, because the procedure the pilot
// asked for is not a reason to clear them off a runway nobody is using.
func (m *Module) departureFor(ctx context.Context, field contract.Airport, input contract.Input,
	filed contract.FlightPlan, state State) (contract.Procedure, string, string, string) {
	if choice := state.Departure; choice != nil {
		if choice.None {
			return contract.Procedure{}, "", "", "pilot_asked_for_no_sid"
		}
		if procedure, found := publishedSID(field, choice.Ident); found {
			if transition, runway, refusal := m.flyable(ctx, input, filed, procedure, choice.Transition); refusal == "" {
				return procedure, transition, runway, ""
			}
		}
	}
	return m.departure(ctx, field, input, filed)
}

// departureChanged reports that the pilot's choice of how to leave puts them
// on a different departure from the one in the clearance they hold, so asking
// again is not asking for the same clearance. It compares what the choice
// resolves to now rather than the choice itself: one already folded into the
// clearance, or one the field has since made unflyable, is not a reason to
// reissue on every repeat.
func (m *Module) departureChanged(ctx context.Context, state State, filed contract.FlightPlan, input contract.Input) bool {
	standing := state.Clearance
	if standing == nil || state.Departure == nil || standing.Rules != RulesIFR {
		return false
	}
	field, issue := m.field(ctx, input)
	if issue != "" {
		return false
	}
	procedure, transition, _, _ := m.departureFor(ctx, field, input, filed, state)
	return procedure.Ident != standing.Departure || transition != standing.DepartureTransition
}

// flyable decides whether a published departure can be flown by this flight
// now: off the runway in use, by a transition it publishes, and onto the route
// that was filed. It returns the transition to clear it with, the runway in
// use, and why not.
func (m *Module) flyable(ctx context.Context, input contract.Input,
	filed contract.FlightPlan, procedure contract.Procedure, transition string) (string, string, string) {
	runway, why := m.runwayInUse(ctx, input)
	if why != "" {
		return "", "", refusedNoRunwayInUse
	}
	if !procedure.Serves(runway) {
		// SFO5 is published off 01 and 28, and the field was departing 10 and
		// 19. Whether a different runway is available is Ground's and Tower's
		// question; the runway in use is the facility's answer to it.
		return "", runway, refusedNotOffRunway
	}
	if transition != "" {
		published := ""
		for _, candidate := range procedure.Transitions {
			if canonicalProcedure(candidate) == canonicalProcedure(transition) {
				published = candidate
				break
			}
		}
		if published == "" {
			return "", runway, refusedNoSuchTransit
		}
		transition = published
	}

	route := strings.TrimSpace(filed.Route)
	if planIsNotThisDeparture(filed, input.Station.Facility) != "" {
		// Somebody else's plan, or an earlier leg. There is no filed route here
		// for a departure to have to join.
		route = ""
	}
	fixes := routeFixes(route)
	onRoute := func(fix string) bool {
		fix = strings.ToUpper(strings.TrimSpace(fix))
		if fixes[fix] {
			return true
		}
		for _, point := range filed.Fixes {
			if strings.EqualFold(strings.TrimSpace(point.Ident), fix) {
				return true
			}
		}
		return false
	}
	if transition != "" {
		// A transition is where the procedure hands the aircraft to the route,
		// and "then, as filed" is only a route if it starts there.
		if route != "" && !onRoute(transition) {
			return "", runway, refusedDoesNotJoin
		}
		return transition, runway, ""
	}
	if route == "" || procedure.RadarVectored || fixes[strings.ToUpper(strings.TrimSpace(procedure.Ident))] {
		// Nothing to join, a departure that ends in vectors to the route, or
		// the one they filed.
		return transitionFor(procedure, route), runway, ""
	}
	if found := transitionFor(procedure, route); found != "" {
		return found, runway, ""
	}
	if _, joining, found := joinsNavlog([]contract.Procedure{procedure}, runway, filed.Fixes); found {
		return joining, runway, ""
	}
	last := ""
	for _, leg := range procedure.Path(runway, "") {
		if leg.Fix != "" {
			last = leg.Fix
		}
	}
	if last != "" && onRoute(last) {
		return "", runway, ""
	}
	return "", runway, refusedDoesNotJoin
}

// runwayInUse is the facility's runway in use, or why there is none.
func (m *Module) runwayInUse(ctx context.Context, input contract.Input) (string, string) {
	if m.configuration == nil {
		return "", "no_runway_configuration_source"
	}
	inUse, known, err := m.configuration.InUse(ctx, input.Station.Facility, contract.FiledQuery(ctx, m.plans, input.Flight.ID, input.Station.Facility, contract.DepartureQuery(input)))
	if err != nil {
		return "", "runway_in_use_lookup_failed"
	}
	if !known {
		return "", "no_runway_in_use"
	}
	return inUse.Runway, ""
}

// publishedSID is the one departure procedure this field publishes under the
// name the pilot said, or nothing.
//
// The name is the model's writing of what was transcribed, and the
// transcriber bends names: "the SFO five", "Sahey four", "SAHAY4". A
// procedure is its letters and its number, so the number has to agree exactly
// and the letters may be one edit out, provided only one procedure is that
// close — two candidates is a name nobody can be sure of, and the honest
// answer then is that no such departure was found.
func publishedSID(field contract.Airport, heard string) (contract.Procedure, bool) {
	want := canonicalProcedure(heard)
	if want == "" {
		return contract.Procedure{}, false
	}
	var near []contract.Procedure
	seen := map[string]bool{}
	wantName, wantNumber := splitProcedure(want)
	for _, procedure := range field.Procedures {
		if procedure.Kind != contract.ProcedureSID {
			continue
		}
		ident := canonicalProcedure(procedure.Ident)
		if ident == want {
			return procedure, true
		}
		if seen[ident] {
			continue
		}
		name, number := splitProcedure(ident)
		if number == wantNumber && len(wantName) >= 3 && len(name) >= 3 &&
			contract.EditDistance(name, wantName) <= 1 {
			seen[ident] = true
			near = append(near, procedure)
		}
	}
	if len(near) == 1 {
		return near[0], true
	}
	return contract.Procedure{}, false
}

// declinesSID is the pilot asking to leave on no departure procedure at all.
func declinesSID(heard string) bool {
	switch canonicalProcedure(heard) {
	case "NONE", "NO", "NOSID", "NOSIDS", "NODP":
		return true
	default:
		return false
	}
}

// numberWords are the digits a procedure's revision is said in.
var numberWords = map[string]string{
	"ZERO": "0", "ONE": "1", "TWO": "2", "THREE": "3", "FOUR": "4", "FIVE": "5",
	"SIX": "6", "SEVEN": "7", "EIGHT": "8", "NINE": "9", "NINER": "9",
}

// canonicalProcedure is a procedure name reduced to letters and digits, with
// spoken digits written as digits and the words around the name dropped:
// "the SFO five departure" is "SFO5".
func canonicalProcedure(text string) string {
	words := strings.FieldsFunc(strings.ToUpper(text), func(char rune) bool {
		return !unicode.IsLetter(char) && !unicode.IsDigit(char)
	})
	var out strings.Builder
	for _, word := range words {
		switch word {
		case "THE", "DEPARTURE", "SID", "RNAV", "PLEASE", "REQUEST", "TRANSITION":
			if word == "SID" && out.Len() == 2 && out.String() == "NO" {
				out.WriteString(word)
			}
			continue
		}
		if digit, spoken := numberWords[word]; spoken {
			out.WriteString(digit)
			continue
		}
		out.WriteString(word)
	}
	return out.String()
}

// splitProcedure is a canonical name's letters and its trailing number.
func splitProcedure(ident string) (string, string) {
	cut := len(ident)
	for cut > 0 && ident[cut-1] >= '0' && ident[cut-1] <= '9' {
		cut--
	}
	return ident[:cut], ident[cut:]
}
