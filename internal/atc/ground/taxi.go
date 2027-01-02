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

// amendment is what makes a taxi planned by Ground differ from one the pilot
// asked for.
type amendment struct {
	// Reason is said after the callsign and before the instruction.
	Reason contract.Words
	// Around are aircraft standing where no route may pass (reroute).
	Around []geo.Point
	// Clear is an aircraft the route has to pass with room for both wings (breakHeadOn).
	Clear *contract.Track
	// Round is pavement the route may not go over the way it is held (roundReserved).
	Round []contract.SurfaceZone
	// On is the piece of taxiway the aircraft is on, the way it points, where
	// the route has to start there rather than at the nearest charted point,
	// which can be on the taxiway beside it (watchRoute).
	On *contract.SurfaceEdge
}

// taxiAround is taxi with an amendment: the taxi planned again by Ground rather
// than asked for.
//
// An aircraft given no route keeps none of the pavement its gate was chosen by. To
// everybody else it would be one on its way over it, standing there for good.
func (m *Module) taxiAround(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement, change amendment) (contract.Outcome, error) {
	rec.reached = nil
	outcome, err := m.planTaxi(ctx, rec, state, input, judged, change)
	if len(rec.reached) > 0 && m.zones != nil && (err != nil || !issues(outcome)) {
		_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, rec.reached...)
	}
	return outcome, err
}

func (m *Module) planTaxi(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement, change amendment) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	request := assembleTaxiConversation(state, input, judged)
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	field = field.directed(m.fieldRunway(ctx, input))
	usual := field
	if len(change.Around) > 0 {
		field = field.avoiding(change.Around)
	}
	if len(change.Round) > 0 {
		field = field.goingRound(change.Round)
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
	// the aircraft and against everybody else; a request that names none is
	// given one.
	askedGate := false
	if pending := state.openTaxiConversation(input.Since()); pending != nil && pending.Needed == "gate" {
		askedGate = true
	}
	var refusal contract.Words
	// A gate this position chooses is one the aircraft can be sent to now.
	var reach gateReach
	if origin, located := m.locate(field, input, request.Origin); located {
		reach = m.reachFrom(ctx, field, state, input, origin)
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
	case !resolved && (genericParking(said) || (askedGate && strings.TrimSpace(said) == "") ||
		!namesAPlace(said) && state.Taxi == nil && yetToPark(field, state, input)):
		// A pilot who asks for a gate without naming one is given one the
		// aircraft fits rather than asked which
		// (docs/architecture/pilot-menu.md). So is one who has just landed and names nowhere.
		chosen, found := m.suggestStand(ctx, rec, field, input, m.standNeeds(ctx, input), "", reach)
		if !found {
			return rec.speak(input, contract.CategoryAdvisory, noGateWords(callsign))
		}
		destination = target{place: place{Label: chosen.Name}, candidates: []contract.SurfaceNode{chosen}}
		resolved = true
	case !resolved && numberedStand(said):
		// A gate or stand the field does not publish. Asking "say destination"
		// would only get the same answer, so the pilot is told there is no such
		// place and given one the aircraft fits, or "unable" where there is
		// none to give.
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
		// names nowhere, is not asking for a new one. Treating "continue to
		// taxi" as a request would give an arrival the departure default. The
		// instruction stands, and a pilot who has lost it can ask for it again
		// (question).
		return rec.Silent("ground_taxi_continues")
	}
	if !resolved && !namesAPlace(said) {
		// A departure that named nowhere is asking for the runway in use. The
		// test is not an empty slot: the model may return words such as "ready
		// for taxi" as the destination.
		destination, resolved = field.destination(m.inUse(ctx, input))
	}
	if !resolved {
		// The destination is not one this field has, or none was said and no
		// runway is known to be in use. Ground asks rather than picks one.
		request.Destination = ""
		request.Needed = "destination"
		rec.Add(eventTaxiRequestNoted, taxiRequestNoted{Conversation: request})
		return rec.speak(input, contract.CategoryAdvisory, sayDestinationWords(callsign))
	}
	origin, located := m.locate(field, input, request.Origin)
	origin = startFor(field, state, input, origin, destination.candidates...)
	if _, on, _ := field.start(input.World.Ownship); on != nil && change.On == nil {
		change.On = on
		if field.blockedAhead(input.World.Ownship.Position(), field.nodes[on.To]) {
			return rec.Silent("ground_no_way_round_from_here")
		}
	}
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
	if len(change.Round) > 0 {
		if !usual.worthGoingRound(origin.ID, facingOf(input.World.Ownship, origin), destination, path) {
			return rec.Silent("ground_way_round_too_long")
		}
		if rec.refused = m.standingBy(ctx, field, input, places); len(rec.refused) > 0 {
			return rec.Silent("ground_way_round_blocked")
		}
	}

	if change.Clear != nil && !m.clearOf(ctx, field, input, *change.Clear, places) {
		return rec.Silent("ground_way_round_blocked")
	}

	// A target this position cannot account for, or one coming the other way,
	// stops the aircraft before any authority is taken. An aircraft going the
	// same way is a queue, and the instruction goes out behind it.
	ahead, traffic := blockingTraffic(field, input, places, input.Since(), m.taxiing(ctx, input))
	var follow contract.Words
	switch traffic {
	case trafficHold:
		return m.holdRequest(ctx, rec, state, input, callsign, taxiHeldForTraffic{
			Where: ahead.where, Why: ahead.why,
			Traffic: ahead.track.Callsign, TrackID: ahead.track.ID, Conversation: request,
		}, change.Reason)
	case trafficFollow:
		// A leader that cannot be described gives the pilot nothing to look
		// for, so the aircraft holds instead.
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

	// The pavement is taken before the instruction is spoken, because another
	// console could otherwise give it to somebody coming the other way in
	// between.
	fieldRunway := m.inUse(ctx, input)
	flow := fieldRunway
	if destination.place.Runway && !strings.Contains(destination.place.Label, "/") {
		flow = destination.place.Label
	}
	holds := field.holdPoints(places, arrival, flow)
	reservedTo := reserveUpTo(field, places, path, arrival, destination.place, holds)
	reservation, authoritative := m.reserveNewRoute(ctx, input, places, reservedTo, state.standsPushed())
	if authoritative && !reservation.Granted {
		rec.refused = reservation.Conflicts
		return m.holdRequest(ctx, rec, state, input, callsign, taxiHeldForTraffic{
			Where: conflictsPlace(field, reservation.Conflicts), Why: "reserved", By: refusedBy(input, reservation.Conflicts), Conversation: request,
		}, change.Reason)
	}

	// A route joining another aircraft's at an intersection, taken after
	// theirs, goes second: the pilot is told to give way to it. One already
	// told to follow somebody has its order. A joining aircraft that is not in
	// the picture cannot be described, and is left to watchSpacing rather than
	// held for a leader that may be a long way from the join.
	var giveWay *taxiGivesWay
	var giveWayAt *geo.Point
	merging := reservation.Merging
	if follow != nil {
		// One that stands at a junction before the leader comes first.
		merging = m.standAtJoin(ctx, field, input, places, merging, ahead.track)
	}
	if (follow == nil || len(merging) > 0) && reservation.Granted {
		for _, joining := range merging {
			track, seen := trackOf(input, joining.FlightID)
			if !seen || m.givesWayThere(ctx, input, joining) {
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

	// A new route replaces the old one. What the old one held and this one does
	// not is released only now, after the reservation, so a refused amendment
	// never costs the aircraft the authority it already had.
	if state.Taxi != nil {
		m.releaseSuperseded(ctx, input, state.Taxi.Path, places)
	}
	m.markGivesWay(ctx, input, field, state.Taxi, places, giveWayAt)
	// So does the push it followed, now that the aircraft is off it.
	m.releasePushback(ctx, input, state, places)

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
		Flow:              flow,
		FieldRunway:       fieldRunway,
		Reserved:          input.Since(),
		ReservedTo:        reservedTo,
		AskedAt:           input.Since(),
		IssuedAt:          input.Since(),
	}
	instruction.setHolds(holds)
	instruction.Route, instruction.AlongRunways = field.routeLegs(origin.ID, path)
	instruction.Phrase = contract.PhraseOf(taxiWords(callsign, destination.place, instruction.Route,
		instruction.AlongRunways, runwaysOf(holds), follow))
	if refusal != nil {
		instruction.Phrase = contract.PhraseOf(because(callsign, refusal, instruction.Words()))
	}

	instruction.IssuedAtTurn = input.Flight.TurnsCaptured
	taxi := taxiElement(field, instruction, runwaysOf(holds))
	// Where to give way, for an aircraft that flies the element rather than
	// hears the words.
	taxi.GiveWayAt = giveWayAt
	instruction.Taxi = &taxi
	instruction.Standing = m.markStanding(ctx, input, instruction.Inbound)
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
	return rec.instruct(input, contract.CategoryInstruction, instruction.Words(), instruction.taxiElements(), timers...)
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
		// model put it in. Left as an origin, the request would name nowhere
		// and be given the departure runway.
		destination, origin = origin, ""
	}
	if destination != "" {
		request.Destination, request.InUse = destination, ""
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
// "Hold position" replaces whatever instruction the aircraft was following, so
// that instruction and its pavement both go. Left in force, it would be watched
// as a taxi underway and the held request never resumed. In a trial nothing is said,
// so nothing goes.
//
// Reason is why the aircraft is being told, where it did not ask.
func (m *Module) holdRequest(ctx context.Context, rec *recorder, state State, input contract.Input, callsign string, held taxiHeldForTraffic, reason contract.Words) (contract.Outcome, error) {
	if state.Taxi != nil {
		held.Supersedes = state.Taxi.ID
		if !rec.trial {
			m.releaseRoute(ctx, input)
		}
	}
	if held.Conversation.InUse == "" {
		held.Conversation.InUse = m.inUse(ctx, input)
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

// crossingLine is the hold line of the first runway a route has to cross, which
// is where it begins for an aircraft standing at the line it is sent over.
func (d *diagram) crossingLine(origin string, path []contract.SurfaceEdge, arrival contract.SurfaceNode) (contract.SurfaceNode, bool) {
	if origin != arrival.ID && d.crossesFromStart(nodeIDs(origin, path)) {
		return d.nodes[origin], true
	}
	return d.firstCrossing(origin, path, arrival.ID)
}

// crossesFromStart reports a route that begins at a hold line and goes over its
// runway from there.
func (d *diagram) crossesFromStart(path []string) bool {
	if len(path) < 2 {
		return false
	}
	at := d.nodes[path[0]]
	if at.Kind != contract.SurfaceRunwayHold {
		return false
	}
	runway, known := d.surface.FindRunway(at.Runway)
	return known && d.entersFrom(path, 0, runway)
}

// locate is where Ground believes the aircraft is standing. Telemetry comes
// first; the pilot's own words are the fallback for an aircraft whose position
// is missing or nowhere near the field.
func (*Module) locate(field *diagram, input contract.Input, said string) (contract.SurfaceNode, bool) {
	if node, _, found := field.start(input.World.Ownship); found {
		return node, true
	}
	return field.named(said)
}

// namesAPlace reports whether the pilot's words are about somewhere to go. A
// pilot who named nowhere is assigned the runway in use, and one who named a
// place this field does not have is asked, rather than sent to a runway instead
// of a gate.
//
// Runways, gates and stands are all numbered, so words with neither a parking
// word nor a number are not a destination. An unnumbered place said in words
// this list does not know therefore still gets the runway in use
// (docs/ground.md).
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
