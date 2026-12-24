package ground

import (
	"context"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// taxi turns a request into an instruction, or into the question Ground has to
// ask before it can give one.
func (m *Module) taxi(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	if state.Taxi != nil && state.Taxi.ReadBack && !namesAPlace(slot(judged, "destination")) &&
		state.openTaxiConversation(input.Since()) == nil {
		// A pilot taxiing who asks to taxi and names nowhere is working to what
		// they hold, unless they are no longer on it.
		if field, _ := m.field(ctx, input); field != nil && m.offRoute(field, state, input) {
			return m.reportedOffRoute(ctx, rec, state, input, judged)
		}
	}
	return m.taxiWith(ctx, rec, state, input, judged, nil)
}

// taxiWith is taxi with words said after the callsign and before the
// instruction, such as "runway change": a reason the pilot is being given a
// route they did not ask for.
func (m *Module) taxiWith(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement, reason contract.Words) (contract.Outcome, error) {
	return m.taxiAround(ctx, rec, state, input, judged, amendment{Reason: reason})
}

// amendment is what makes a taxi different from one the pilot asked for.
type amendment struct {
	// Reason is said after the callsign and before the instruction.
	Reason contract.Words
	// Around are aircraft standing where no route may pass (reroute).
	Around []geo.Point
	// On is the piece of taxiway the aircraft is on, the way it points, where
	// the route has to start there rather than at the nearest charted point,
	// which can be on the taxiway beside it (watchRoute).
	On *contract.SurfaceEdge
}

// taxiAround is taxi with an amendment: the taxi planned again by Ground rather
// than asked for.
func (m *Module) taxiAround(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement, change amendment) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	request := assembleTaxiConversation(state, input, judged)
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	if len(change.Around) > 0 {
		field = field.avoiding(change.Around)
	}
	said := request.Destination
	if taxiway, asked := intersectionOnly(said); asked {
		// "Request Kilo intersection" names the entry and not the runway: the
		// runway is the one already given, or the one in use.
		runway := m.inUse(ctx, input)
		if state.Taxi != nil && state.Taxi.DestinationRunway {
			runway = state.Taxi.Destination
		}
		if runway != "" {
			said = "runway " + runway + " at " + taxiway
		}
	}
	destination, resolved := field.destination(said)

	// A gate, for an arrival (gates.go). One the pilot named is checked against
	// the aircraft and against everybody else; a request for "the gate" is
	// asked which, and an answer that names none gets one named.
	askedGate := false
	if pending := state.openTaxiConversation(input.Since()); pending != nil && pending.Needed == "gate" {
		askedGate = true
	}
	var refusal contract.Words
	// A gate this position chooses is one the aircraft can be sent to now.
	var reach gateReach
	if origin, located := m.locate(field, input, request.Origin); located {
		reach = m.reachFrom(ctx, field, input, origin)
	}
	switch {
	case resolved && len(destination.candidates) > 0 && destination.candidates[0].Kind == contract.SurfaceParking:
		need := m.standNeeds(ctx, input)
		named := destination.candidates[0]
		if why := m.standRefusal(ctx, rec, input, named, need); why != "" {
			other, found := m.suggestStand(ctx, rec, field, input, need, named.Name, reach)
			if !found {
				return rec.speak(input, contract.CategoryAdvisory, noGateWords(callsign))
			}
			refusal = gateRefusalWords(named.Name, why)
			destination = target{place: place{Label: other.Name}, candidates: []contract.SurfaceNode{other}}
		}
	case !resolved && (genericParking(said) || (askedGate && strings.TrimSpace(said) == "")):
		// A pilot who asks for a gate without naming one is given one the
		// aircraft fits, rather than asked which: a pilot in a simulator has
		// no company to ask, and one calling by button cannot answer "say
		// gate" at all (docs/architecture/pilot-menu.md). A gate they do name
		// is still the one they get, where it fits.
		chosen, found := m.suggestStand(ctx, rec, field, input, m.standNeeds(ctx, input), "", reach)
		if !found {
			return rec.speak(input, contract.CategoryAdvisory, noGateWords(callsign))
		}
		destination = target{place: place{Label: chosen.Name}, candidates: []contract.SurfaceNode{chosen}}
		resolved = true
	case !resolved && numberedStand(said):
		// A gate or stand the field does not publish. Asking "say destination"
		// again gets the same answer: into VECC the pilot asked for gate 8 four
		// times, and VECC's gates are 41 to 61 (#1101). They are told there is
		// no such place and given one the aircraft fits, or "unable" with the
		// place named where there is none to give.
		chosen, found := m.suggestStand(ctx, rec, field, input, m.standNeeds(ctx, input), "", reach)
		if !found {
			return rec.speak(input, contract.CategoryAdvisory, unableWords(callsign, place{Label: said}))
		}
		refusal = gateUnknownWords(said)
		destination = target{place: place{Label: chosen.Name}, candidates: []contract.SurfaceNode{chosen}}
		resolved = true
	}
	if resolved && len(destination.candidates) > 0 && destination.candidates[0].Kind == contract.SurfaceParking &&
		state.Stand != "" && !strings.EqualFold(state.Stand, destination.candidates[0].Name) && m.stands != nil {
		// A different gate from the one held: the old one goes back.
		_ = m.stands.Release(ctx, input.Station.Facility, state.Stand, input.Flight.ID)
	}

	if !resolved && !namesAPlace(said) && state.Taxi != nil && state.Taxi.ReadBack {
		// A pilot already taxiing on an instruction they have read back, who
		// names nowhere, is not asking for a new one. Into Sydney ANZ1551 was
		// taxiing to gate 112. It was held for an A333, told "continue taxi",
		// and answered "continue to taxi". Ground read that as a request
		// naming nowhere, gave the departure default, "taxi to runway three four
		// left", and handed the arrival to Tower six seconds later. The
		// instruction they hold stands, and a pilot who has lost it asks for it
		// again (question), which is answered with it.
		return rec.Silent("ground_taxi_continues")
	}
	if !resolved && !namesAPlace(said) {
		// A departure that named nowhere is asking for the runway in use, which
		// is a fact about the field rather than a choice Ground makes. Where the
		// field has no answer, neither does this.
		//
		// "Named nowhere" is not the same as "left the slot empty". A pilot who
		// says only "ready for taxi" has named nowhere, and the model has been
		// seen returning those very words as the destination — at which point a
		// controller that only checked for an empty slot asked a pilot who had
		// made a complete and ordinary request to say where they were going.
		destination, resolved = field.destination(m.inUse(ctx, input))
	}
	if !resolved {
		// The model may have heard a destination this field does not have, or
		// none at all, and nothing published says which runway to offer. Either
		// way Ground asks rather than picks one.
		request.Destination = ""
		request.Needed = "destination"
		rec.Add(eventTaxiRequestNoted, taxiRequestNoted{Conversation: request})
		return rec.speak(input, contract.CategoryAdvisory, sayDestinationWords(callsign))
	}
	origin, located := m.locate(field, input, request.Origin)
	if change.On != nil {
		origin, located = field.nodes[change.On.To]
	}
	if !located {
		request.Needed = "position"
		rec.Add(eventTaxiRequestNoted, taxiRequestNoted{Conversation: request})
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign))
	}
	path, arrival, routed := field.route(origin.ID, facingOf(input.World.Ownship, origin),
		destination.candidates, destination.fromThreshold)
	if !routed {
		return rec.speak(input, contract.CategoryAdvisory, unableWords(callsign, destination.place))
	}
	if on := change.On; on != nil && (len(path) == 0 || path[0].To != on.From) {
		// The route goes on from the end of the segment the aircraft is on, so
		// it starts with that segment. One that goes back starts with it too,
		// the other way, and needs nothing added.
		path = append([]contract.SurfaceEdge{*on}, path...)
		origin = field.nodes[on.From]
	}
	places := nodeIDs(origin.ID, path)

	// Somebody already on the route decides what happens next, and there are
	// three answers rather than two. A target this position cannot account for
	// — or one coming the other way — stops the aircraft before any authority
	// is taken: that is not evidence of a clear taxiway and not something to
	// route an aircraft through and find out. An aircraft going the same way is
	// a queue, and the instruction goes out behind it.
	ahead, traffic := blockingTraffic(field, input, places, input.Since(), m.taxiing(ctx, input))
	var follow contract.Words
	switch traffic {
	case trafficHold:
		return m.holdRequest(ctx, rec, state, input, callsign, taxiHeldForTraffic{
			Where: ahead.where, Why: ahead.why,
			Traffic: ahead.track.Callsign, Conversation: request,
		}, change.Reason)
	case trafficFollow:
		// A leader this console can describe. One it cannot is not a follow at
		// all — the pilot would have nothing to look for — and it holds
		// instead, which is where an unnameable target belongs anyway.
		described, sayable := followWords(ahead.track)
		if !sayable {
			return m.holdRequest(ctx, rec, state, input, callsign, taxiHeldForTraffic{
				Where: ahead.where, Why: "unsayable", Conversation: request,
			}, change.Reason)
		}
		follow = described
	case trafficClear:
		// Nobody on the route to stop for or to follow.
	}

	// The pavement is taken before the instruction is spoken, for the same
	// reason a runway is: between deciding and transmitting, another console
	// can give the same taxiway to somebody coming the other way.
	reservation, authoritative := m.reserveRoute(ctx, input, places)
	if authoritative && !reservation.Granted {
		return m.holdRequest(ctx, rec, state, input, callsign, taxiHeldForTraffic{
			Where: conflictsPlace(field, reservation.Conflicts), Why: "reserved", Conversation: request,
		}, change.Reason)
	}

	// A route joining another aircraft's at an intersection, taken after
	// theirs, goes second: the pilot is told to give way to it. One already
	// told to follow somebody has its order, and a joining aircraft that is
	// not in the picture to be described is left to the spacing Ground keeps
	// as it watches (watchSpacing) rather than held at the gate for minutes
	// behind a leader that may be a long way from the join (#1081).
	var giveWay *taxiGivesWay
	var giveWayAt *geo.Point
	if follow == nil && reservation.Granted {
		for _, joining := range reservation.Merging {
			track, seen := trackOf(input, joining.FlightID)
			if !seen {
				continue
			}
			if words, sayable := giveWayWords(track); sayable {
				follow = words
				giveWay = &taxiGivesWay{
					Where: conflictPlace(field, joining), Traffic: track.Callsign,
					AircraftType: track.AircraftType,
				}
				if node, isPoint := joining.At(); isPoint {
					if join, known := field.nodes[node]; known {
						point := geo.At(join.LatitudeDeg, join.LongitudeDeg)
						giveWayAt = &point
					}
				}
				break
			}
		}
	}

	// A new route replaces the old one. Whatever the previous instruction held
	// and this one does not is given back now: reserving first and releasing
	// after means a refused amendment never costs the aircraft the authority it
	// already had.
	if state.Taxi != nil {
		m.releaseSuperseded(ctx, input, state.Taxi.Path, places)
	}
	// So does the push it followed, now that the aircraft is off it.
	m.releasePushback(ctx, input, state, places)

	fieldRunway := m.inUse(ctx, input)
	flow := fieldRunway
	if destination.place.Runway && !strings.Contains(destination.place.Label, "/") {
		flow = destination.place.Label
	}
	if refusal == nil {
		refusal = change.Reason
	}
	instruction := TaxiInstruction{
		ID:                input.TransmissionID(),
		Destination:       destination.place.Label,
		DestinationNode:   arrival.ID,
		DestinationRunway: destination.place.Runway,
		Intersection:      destination.place.At,
		Inbound:           arrival.Kind == contract.SurfaceParking,
		Path:              places,
		HoldShort:         holdShortFor(field, origin.ID, path, arrival, flow),
		Flow:              flow,
		FieldRunway:       fieldRunway,
		Reserved:          input.Since(),
	}
	instruction.Route, instruction.AlongRunways = field.routeLegs(origin.ID, path)
	instruction.Phrase = contract.PhraseOf(taxiWords(callsign, destination.place, instruction.Route,
		instruction.AlongRunways, instruction.HoldShort, follow))
	if refusal != nil {
		instruction.Phrase = contract.PhraseOf(because(callsign, refusal, instruction.Words()))
	}

	instruction.IssuedAtTurn = input.Flight.TurnsCaptured
	taxi := taxiElement(field, instruction, instruction.HoldShort)
	// Where to give way, for an aircraft that flies the element rather than
	// hears the words: UAL682 at San Diego was told to give way to QXE2088
	// and pulled out in front of it at the join.
	taxi.GiveWayAt = giveWayAt
	instruction.Taxi = &taxi
	rec.Add(eventTaxiIssued, taxiIssued{Instruction: instruction})
	if follow != nil {
		rec.Add(eventTaxiFollowsTraffic, taxiFollowsTraffic{
			Where: ahead.where, Traffic: ahead.track.Callsign,
			AircraftType: ahead.track.AircraftType,
		})
	}
	if giveWay != nil {
		rec.Add(eventTaxiGivesWay, *giveWay)
	}
	timers := []contract.TimerChange{readbackTimer(instruction.ID, input.Since(), instruction.Words())}
	if state.Taxi != nil && state.Taxi.ID != instruction.ID {
		timers = append([]contract.TimerChange{cancelReadbackTimer(state.Taxi.ID)}, timers...)
	}
	return rec.instruct(input, contract.CategoryInstruction, instruction.Words(), instruction.taxiElements(instruction.HoldShort), timers...)
}

func assembleTaxiConversation(state State, input contract.Input, judged judgement) TaxiConversation {
	request := TaxiConversation{Requested: true, UpdatedAt: input.Since()}
	if pending := state.openTaxiConversation(input.Since()); pending != nil {
		request = *pending
		request.Requested = true
		request.UpdatedAt = input.Since()
	}
	destination, origin := slot(judged, "destination", "runway"), slot(judged, "origin")
	if destination == "" && origin != "" && request.Needed == "destination" {
		// The answer to "say destination" is a destination, whichever slot the
		// model put it in. Into VECC the pilot answered "Gate 8" and the model
		// filed it as the origin, so the request still named nowhere and was
		// given the departure runway: an arrival sent to runway 01L (#1101).
		destination, origin = origin, ""
	}
	if destination != "" {
		request.Destination = destination
	}
	if origin != "" {
		request.Origin = origin
	}
	request.Needed = ""
	return request
}

// taxiDetail is meaningful only as an answer to Ground's own open question.
// Without that transaction, a bare place name is not enough evidence to move
// an aircraft or decide which request it belongs to.
func (m *Module) taxiDetail(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, error) {
	pending := state.openTaxiConversation(input.Since())
	if pending == nil || !pending.Requested {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	if slot(judged, "destination", "runway", "origin") == "" {
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
	return m.taxi(ctx, rec, state, input, judged)
}

// holdRequest tells a pilot whose taxi request cannot go yet to hold position,
// and keeps the request to answer once the way is clear.
//
// "Hold position" replaces whatever instruction the aircraft was following.
// Into Atlanta DAL1237, cleared to T1, asked for F9 instead and was held; the
// T1 instruction stayed in force, so Ground watched it as a taxi underway and
// never came back to the request it had held, and the pavement to T1 stayed
// DAL1237's. The instruction goes, and so does its pavement.
//
// Reason is why the aircraft is being told, where it did not ask.
func (m *Module) holdRequest(ctx context.Context, rec *recorder, state State, input contract.Input, callsign string, held taxiHeldForTraffic, reason contract.Words) (contract.Outcome, error) {
	if state.Taxi != nil {
		held.Supersedes = state.Taxi.ID
		m.releaseRoute(ctx, input)
	}
	rec.Add(eventTaxiHeldForTraffic, held)
	return rec.instruct(input, contract.CategoryInstruction,
		because(callsign, reason, holdForTrafficWords(callsign, held.Where)), []contract.Element{contract.Actionless(contract.ElementHoldPosition)})
}

// progressiveRequest is help following an instruction, not a substitute for
// one. A pilot who is lost still has to have somewhere to be going.
func (m *Module) progressiveRequest(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Taxi == nil {
		return rec.speak(input, contract.CategoryAdvisory, sayDestinationWords(callsign))
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	if m.offRoute(field, state, input) {
		// Lost, and not on the route: the next piece of it is no use to them.
		return m.reportedOffRoute(ctx, rec, state, input, judgement{})
	}
	step, words, ok := nextStep(field, *state.Taxi, input)
	if !ok {
		return rec.speak(input, contract.CategoryAdvisory, sayPositionWords(callsign))
	}
	rec.Add(eventProgressiveStarted, progressiveStarted{Step: step})
	return rec.speak(input, contract.CategoryInstruction, words)
}

// holdShortFor is where the instruction stops.
//
// An aircraft can be sent all the way to its destination and still have to stop
// on the way: the first runway the route meets is not Ground's to give away.
// When the route meets none, a departure still stops at the runway it was sent
// to, because Ground does not put anybody on pavement it does not own.
//
// An aircraft standing at a hold line, sent over the runway it protects, is
// held at it (G93).
func holdShortFor(field *diagram, origin string, path []contract.SurfaceEdge, arrival contract.SurfaceNode, flow string) string {
	if at := field.nodes[origin]; at.Kind == contract.SurfaceRunwayHold && origin != arrival.ID {
		if runway, known := field.surface.FindRunway(at.Runway); known && field.entersFrom(nodeIDs(origin, path), 0, runway) {
			return field.flowEnd(at.Runway, flow)
		}
	}
	if crossing, found := field.firstCrossing(origin, path, arrival.ID); found {
		return field.flowEnd(crossing.Runway, flow)
	}
	if arrival.Kind == contract.SurfaceRunwayHold {
		return field.flowEnd(arrival.Runway, flow)
	}
	return ""
}

// locate is where Ground believes the aircraft is standing.
//
// Telemetry first, because the console can see the aircraft and a position slot
// is only what somebody said into a radio. The pilot's own words are the
// fallback for an aircraft whose position is missing or nowhere near the field.
func (*Module) locate(field *diagram, input contract.Input, said string) (contract.SurfaceNode, bool) {
	if node, meters, found := field.nearest(input.World.Ownship); found && meters <= locatedMeters {
		return node, true
	}
	return field.named(said)
}

// namesAPlace reports whether the pilot's words are about somewhere to go.
//
// It is the difference between a pilot who did not say where they are going and
// a pilot who named a place this field does not have, and the two get opposite
// answers: the first is assigned the runway in use, and the second is asked,
// because sending an aircraft that asked for a gate to a runway instead would
// be worse than any question.
//
// Every place a controller can be asked for is either a parking word or a
// number — runways, gates and stands are all numbered — so words with neither
// are not a destination at all. That is deliberately conservative in the
// direction of asking: an unnumbered place this field does not have, said in
// words this list does not know, still falls through to the runway in use, and
// that residue is written down in docs/ground.md rather than guessed at here.
func namesAPlace(said string) bool {
	said = strings.TrimSpace(said)
	if said == "" {
		return false
	}
	if inboundDestination(said) {
		return true
	}
	for _, char := range said {
		if unicode.IsDigit(char) {
			return true
		}
	}
	for word := range strings.FieldsSeq(strings.ToLower(said)) {
		if surfaceDigits[strings.Trim(word, ".,")] != "" {
			return true
		}
	}
	return false
}

// numberedStand is a gate or stand named by its number: "gate 8", "stand
// B12", "gate eight". The field either publishes it or it does not exist.
func numberedStand(said string) bool {
	lower := strings.ToLower(said)
	if !strings.Contains(lower, "gate") && !strings.Contains(lower, "stand") {
		return false
	}
	return namesAPlace(normalizeParking(lower))
}

func inboundDestination(destination string) bool {
	said := strings.ToLower(destination)
	for _, word := range []string{"gate", "stand", "ramp", "apron", "parking", "terminal", "fbo"} {
		if strings.Contains(said, word) {
			return true
		}
	}
	return false
}

// intersectionOnly reads a request for an intersection that names no runway:
// "intersection Kilo", "Kilo intersection", "at Charlie five".
func intersectionOnly(said string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(said))
	if lower == "" || strings.Contains(lower, "runway") {
		return "", false
	}
	switch {
	case strings.HasPrefix(lower, "intersection "):
		lower = strings.TrimPrefix(lower, "intersection ")
	case strings.HasSuffix(lower, " intersection"):
		lower = strings.TrimSuffix(lower, " intersection")
	case strings.HasPrefix(lower, "at "):
		lower = strings.TrimPrefix(lower, "at ")
	default:
		return "", false
	}
	taxiway := taxiwayIdent(lower)
	return taxiway, taxiway != ""
}
