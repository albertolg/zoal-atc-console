package ground

import (
	"context"
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Two aircraft that cannot both go on.
//
// A spacing hold ends when the aircraft ahead moves, so two aircraft each held
// behind the other would wait forever, with everything queued behind them. The
// order here is that the departure is sent out another way and the arrival
// waits for it to go.
//
// An arrival gives way to traffic coming out of where it is going (watchRamp):
// it is stopped short, and the pavement ahead of it goes back so the departure
// can be routed out. A departure stopped behind an aircraft that is not going
// its way is routed round it after a wait (breakHeadOn, rerouteHeld). An
// arrival waits longer before it is routed round anything, so the two do not
// turn away from each other at once.
const (
	// outboundPatience is how long a departure waits behind an aircraft that is
	// not going its way before Ground routes it round. It is long enough for a
	// push to finish and a held aircraft to be sent.
	outboundPatience = time.Minute
	// inboundPatience is the same for an arrival, which gives way.
	inboundPatience = 3 * time.Minute
	// patienceSpread is how many seconds later than its patience one aircraft
	// may act than another, chosen by its flight ID, so two departures nose to
	// nose do not both turn away on the same report.
	patienceSpread = 60
	// rampWatchMeters is how far ahead an arrival is watched for traffic coming
	// out of where it is going: longer than most taxilanes, so it is stopped
	// before the lane.
	rampWatchMeters = 300.0
	// strandedWatchMeters is how far ahead a departure is watched for an aircraft
	// standing on its route without one of its own: the time to say "hold position"
	// and hear it, and to stop.
	strandedWatchMeters = 200.0
	// wayRoundMeters is how much longer than the usual route one round pavement
	// others hold may be: about a minute and a half of taxiing. A longer one is not
	// given, and the aircraft waits.
	wayRoundMeters = 700.0
)

// patience is how long this aircraft waits behind one that is not moving
// before it is routed round it.
func patience(flightID string, inbound bool) time.Duration {
	base := outboundPatience
	if inbound {
		base = inboundPatience
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(flightID))
	return base + time.Duration(hash.Sum32()%patienceSpread)*time.Second
}

// waited reports a hold that has lasted the aircraft's patience. A hold with no
// recorded start counts as one that has.
func waited(since time.Time, input contract.Input, inbound bool) bool {
	return since.IsZero() || input.Since().Sub(since) >= patience(input.Flight.ID, inbound)
}

// destinationSlot is a taxi's destination as a pilot asking for it again
// would say it, so the route can be planned again from where the aircraft is. A stand is said
// to be one: stand "14B" by its name alone is read as runway 14.
func destinationSlot(instruction TaxiInstruction) string {
	destination := strings.TrimSpace(instruction.Destination)
	if destination == "" {
		return ""
	}
	if !instruction.DestinationRunway {
		return "gate " + destination
	}
	if instruction.Flow != "" && strings.Contains(destination, "/") {
		destination = instruction.Flow
	}
	destination = "runway " + destination
	if instruction.Intersection != "" {
		destination += " at " + instruction.Intersection
	}
	return destination
}

// pathAhead is the part of a route the aircraft has not passed, from the
// place before the one it has reached, as the pavement it still holds is. It is
// all of the route, and false, where how far the aircraft has got is not known.
func pathAhead(field *diagram, input contract.Input, path []string) ([]string, bool) {
	here, known := progressAlong(field, input.World.Ownship, path)
	return path[max(here-1, 0):], known
}

// wayOn is the part of a route to take pavement for. Where how far the aircraft
// has got is not known it begins at the first of it the flight still holds, since
// what is before that was given back when the aircraft was seen past it.
func (m *Module) wayOn(ctx context.Context, field *diagram, input contract.Input, path []string) []string {
	ahead, known := pathAhead(field, input, path)
	if known || m.zones == nil {
		return ahead
	}
	held, err := m.heldForTaxi(ctx, input)
	if err != nil {
		return path
	}
	for i := 0; i+1 < len(path); i++ {
		segment := contract.Segment(input.Station.Facility, input.Flight.ID, path[i], path[i+1])
		if slices.ContainsFunc(held, func(zone contract.SurfaceZone) bool { return zone.Place == segment.Place }) {
			return path[i:]
		}
	}
	return path
}

// trackWithID is the picture's track by its own ID, which is what a spacing
// hold records.
func trackWithID(input contract.Input, id string) (contract.Track, bool) {
	for _, track := range input.World.Tracks {
		if track.ID == id && id != "" {
			return track, true
		}
	}
	return contract.Track{}, false
}

// standingStill is a target on this aircraft's surface, current, and not
// moving.
func standingStill(track contract.Track, input contract.Input) bool {
	trackPosition := track.Position()
	return track.Motion != contract.MotionMoving && onSurfaceWith(track, input.World.Ownship) &&
		trackPosition.Usable() &&
		(!track.Observed() || track.Fresh(input.Since(), trafficFreshness))
}

// goesThisWay reports another flight holding some of this path's pavement the
// same way, from the shared authority: a queue, which waits its turn.
func (m *Module) goesThisWay(ctx context.Context, input contract.Input, track contract.Track, path []string) bool {
	taxiing := m.taxiing(ctx, input)
	if taxiing == nil || track.FlightID == "" {
		return false
	}
	held, known := taxiing(track.FlightID)
	return known && runsWith(held, path)
}

// reroute is the taxi planned again round aircraft standing in the way, said
// with "traffic ahead, new route", or nothing where no route goes round them
// that is clear to issue now.
func (m *Module) reroute(ctx context.Context, rec *recorder, state State, input contract.Input, destination string, around []contract.Track, why string) (contract.Outcome, bool, error) {
	if destination == "" || len(around) == 0 {
		return contract.Outcome{}, false, nil
	}
	obstacles := make([]geo.Point, 0, len(around))
	names := make([]string, 0, len(around))
	for _, track := range around {
		obstacles = append(obstacles, track.Position())
		name := track.Callsign
		if name == "" {
			name = track.ID
		}
		names = append(names, name)
	}
	trial := &recorder{trial: true}
	trial.Add(eventTaxiRerouted, taxiRerouted{Around: names, Why: why})
	change := amendment{Reason: routeAmendedWords(), Around: obstacles}
	if why == whyLocked {
		change.Clear = &around[0]
	}
	outcome, err := m.taxiAround(ctx, trial, state, input, taxiTo(destination), change)
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if !issues(outcome) {
		return contract.Outcome{}, false, nil
	}
	outcome.Events = append(append([]contract.DomainEvent{}, rec.Events...), outcome.Events...)
	return outcome, true, nil
}

// breakHeadOn routes an aircraft stopped behind one that is not going to move
// round it. An aircraft ahead that is nose to nose with this one, holding for
// something else or parked in the way will not move, so the spacing hold would
// never end. One holding this route the same way is a queue and is waited for
// however long it takes, except where two at one junction stand in each other's way
// (orderAtJoins): then one goes another way, if there is one with room.
func (m *Module) breakHeadOn(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input, order joinOrder) (contract.Outcome, bool, error) {
	if state.Taxi == nil || state.SpacingHeld == "" || state.RampHeld != "" || !state.ClearSince.IsZero() ||
		state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" || state.Emergency {
		return contract.Outcome{}, false, nil
	}
	if !waited(state.SpacingHeldAt, input, state.Taxi.Inbound) ||
		input.World.Ownship.GroundspeedKts > spacingMovingKts {
		return contract.Outcome{}, false, nil
	}
	ahead, seen := trackWithID(input, state.SpacingHeld)
	if order.locked {
		ahead, seen = *order.waitFor, true
	}
	if !seen || !standingStill(ahead, input) {
		return contract.Outcome{}, false, nil
	}
	remaining, _ := pathAhead(field, input, state.Taxi.Path)
	if !order.locked && m.goesThisWay(ctx, input, ahead, remaining) {
		return contract.Outcome{}, false, nil
	}
	why := "head_on"
	if order.locked {
		why = whyLocked
	}
	return m.reroute(ctx, rec, state, input, destinationSlot(*state.Taxi), []contract.Track{ahead}, why)
}

// mostRefusals is how many aircraft standing in the way one new route is planned
// round, each found by the route that went round the ones before it.
const mostRefusals = 6

// rerouteHeld routes a taxi held for traffic round the aircraft standing in the
// way, once the hold has lasted long enough to say they are not going.
// resumeHeldTaxi covers a way that clears; this covers one that does not.
//
// It goes round the aircraft that refuse the route, wherever they stand, and then
// round the pavement others hold (roundReserved). Where that finds nothing it goes
// round everything standing still within reach and not parked on a stand as well,
// for a route refused for another reason.
func (m *Module) rerouteHeld(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	request := state.openTaxiConversation(input.Since())
	if request == nil {
		return contract.Outcome{}, false, nil
	}
	if strings.TrimSpace(request.Destination) == "" {
		// A departure that named no runway was held for a taxi to the one in use.
		now := m.inUse(ctx, input)
		if now == "" {
			return contract.Outcome{}, false, nil
		}
		request.Destination = "runway " + now
	}
	if !waited(request.UpdatedAt, input, false) {
		return contract.Outcome{}, false, nil
	}
	field, _ := m.field(ctx, input)
	if field == nil {
		return contract.Outcome{}, false, nil
	}
	refusing, reserved, err := m.refusing(ctx, state, input, request.Destination)
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if outcome, decided, err := m.reroute(ctx, &recorder{}, state, input, request.Destination, refusing, "held"); decided || err != nil {
		return outcome, decided, err
	}
	if outcome, decided, err := m.roundReserved(ctx, state, input, request.Destination, refusing, reserved); decided || err != nil {
		return outcome, decided, err
	}
	return m.reroute(ctx, &recorder{}, state, input, request.Destination, standingNear(field, input, refusing), "held")
}

// refusing is the aircraft standing where this taxi's route goes, and where the
// route round those goes, until one is found that nobody stands on. Where that one
// is refused for what others hold, it is the pavement they hold as well.
//
// The try that finds the way free takes its pavement, and gives it back. The route itself is
// planned after it, and a junction it already held would show nobody to give way to there.
func (m *Module) refusing(ctx context.Context, state State, input contract.Input, destination string) ([]contract.Track, []contract.SurfaceZone, error) {
	var around []contract.Track
	var obstacles []geo.Point
	before, err := m.heldNow(ctx, input)
	if err != nil {
		return nil, nil, err
	}
	for len(around) < mostRefusals {
		trial := &recorder{trial: true}
		outcome, err := m.taxiAround(ctx, trial, state, input, taxiTo(destination), amendment{Around: obstacles})
		if err != nil {
			return nil, nil, err
		}
		track, found := refusedFor(outcome, input)
		if !found || slices.ContainsFunc(around, func(seen contract.Track) bool { return seen.ID == track.ID }) {
			return around, trial.refused, m.giveBackSince(ctx, input, before)
		}
		around = append(around, track)
		obstacles = append(obstacles, track.Position())
	}
	return around, nil, nil
}

// heldNow is the places this flight holds.
func (m *Module) heldNow(ctx context.Context, input contract.Input) ([]string, error) {
	if m.zones == nil {
		return nil, nil
	}
	held, err := m.zones.Held(ctx, input.Station.Facility, input.Flight.ID)
	return namesOf(held), err
}

// giveBackSince releases what this flight has taken since it held only these places.
func (m *Module) giveBackSince(ctx context.Context, input contract.Input, before []string) error {
	now, err := m.heldNow(ctx, input)
	taken := slices.DeleteFunc(now, func(place string) bool { return slices.Contains(before, place) })
	if err != nil || len(taken) == 0 {
		return err
	}
	return m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, taken...)
}

// taxiTo is a request for this destination, as Ground makes one itself.
func taxiTo(destination string) judgement {
	return judgement{Intent: intentTaxiRequest, Confidence: 1, Slots: contract.Slots{"destination": destination}}
}

// refusedFor is the aircraft standing still that a planned taxi was held for.
func refusedFor(outcome contract.Outcome, input contract.Input) (contract.Track, bool) {
	for _, event := range outcome.Events {
		if event.Kind != eventTaxiHeldForTraffic {
			continue
		}
		held, err := contract.DecodeEvent[taxiHeldForTraffic](contract.RoleGround, event)
		if err != nil {
			continue
		}
		if track, seen := trackWithID(input, held.TrackID); seen && standingStill(track, input) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// roundReserved is the taxi planned round pavement other flights hold against it.
// A stream of aircraft can hold a taxiway for as long as it lasts, with none of
// them near.
//
// The new route is reserved whole before it is given, like any other, so what
// refuses it is gone round as well, a few times over. It is given once: the
// request is answered by it, and the aircraft keeps it when the usual way comes free.
func (m *Module) roundReserved(ctx context.Context, state State, input contract.Input, destination string, around []contract.Track, reserved []contract.SurfaceZone) (contract.Outcome, bool, error) {
	change := amendment{Reason: routeAmendedWords()}
	for _, track := range around {
		change.Around = append(change.Around, track.Position())
	}
	refused := reserved
	for range mostRefusals {
		if len(refused) == 0 {
			break
		}
		change.Round = append(change.Round, refused...)
		trial := &recorder{trial: true}
		trial.Add(eventTaxiRerouted, taxiRerouted{Around: holdersOf(input, change.Round), Why: "reserved"})
		outcome, err := m.taxiAround(ctx, trial, state, input, taxiTo(destination), change)
		if err != nil {
			return contract.Outcome{}, true, err
		}
		if issues(outcome) {
			return outcome, true, nil
		}
		refused = trial.refused
	}
	return contract.Outcome{}, false, nil
}

// holdersOf names the flights holding some pavement, each once.
func holdersOf(input contract.Input, zones []contract.SurfaceZone) []string {
	var names []string
	for _, zone := range zones {
		name := zone.FlightID
		if track, seen := trackOf(input, zone.FlightID); seen && track.Callsign != "" {
			name = track.Callsign
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// goingRound is a copy of the diagram whose routes keep off pavement held against
// them. A route may still use it the way its holder does.
func (d *diagram) goingRound(refused []contract.SurfaceZone) *diagram {
	copied := *d
	copied.refused = map[string][]contract.SurfaceZone{}
	for _, zone := range refused {
		zone.Place = unmarked(zone.Place)
		copied.refused[zone.Place] = append(copied.refused[zone.Place], zone)
	}
	return &copied
}

// roundTraffic is a diagram whose routes go round something.
func (d *diagram) roundTraffic() bool {
	return len(d.obstacles) > 0 || len(d.refused) > 0
}

// refuses reports a step from one place to the next, having come from the place
// before, over pavement held against it (goingRound).
func (d *diagram) refuses(before, from, to string) bool {
	if len(d.refused) == 0 {
		return false
	}
	against := func(step contract.SurfaceZone) bool {
		return slices.ContainsFunc(d.refused[step.Place], func(held contract.SurfaceZone) bool {
			step.Facility = held.Facility
			return !held.Compatible(step)
		})
	}
	return against(contract.Segment("", "", from, to)) ||
		before != "" && against(contract.Intersection("", "", before, from, to))
}

// worthGoingRound reports a way round that starts the way the aircraft points, is
// no more than wayRoundMeters longer than the usual one and goes over no more
// runways.
func (d *diagram) worthGoingRound(from string, facing facing, to target, round []contract.SurfaceEdge) bool {
	usual, _, found := d.route(from, facing, to.candidates, to.fromThreshold)
	return found && len(round) > 0 && facing.leaves(d.nodes[round[0].To]) &&
		d.crossings(round) <= d.crossings(usual) &&
		d.metersOf(from, round) <= d.metersOf(from, usual)+wayRoundMeters
}

// metersOf is how far a route is, whichever way its taxiways are preferred.
func (d *diagram) metersOf(from string, path []contract.SurfaceEdge) float64 {
	plain := *d
	plain.against = nil
	return plain.pathMeters(from, path)
}

// whyLocked is two aircraft at one junction with no room for either to pass the other.
const whyLocked = "locked"

// clearOf reports a route that passes an aircraft with room for both wings, from where this
// one stands and not from the first place on it. It may begin nearer than that if it comes no
// nearer than it is now.
func (m *Module) clearOf(ctx context.Context, field *diagram, input contract.Input, other contract.Track, places []string) bool {
	own, at := input.World.Ownship.Position(), other.Position()
	way := []geo.Point{own}
	for _, id := range places {
		node := field.nodes[id]
		way = append(way, node.Position())
	}
	const reported = 1 // a metre: positions are no better than that
	return metersFromWay(at, way) >= min(m.wingClearance(ctx, input, other), own.SurfaceMeters(at)-reported)
}

// standingBy is the pieces of a way round where an aircraft standing still leaves
// no room between the wings, or goes first at a join it stands beside, as pavement
// closed both ways. Behind either, this aircraft would only wait somewhere else. An
// aircraft on a stand is clear of the taxiway, and one at the runway is its queue.
func (m *Module) standingBy(ctx context.Context, field *diagram, input contract.Input, places []string) []contract.SurfaceZone {
	const standing = "standing"
	facility := input.Station.Facility
	var closed []contract.SurfaceZone
	for _, track := range input.World.Tracks {
		at := track.Position()
		if track.FlightID == input.Flight.ID || track.Motion == contract.MotionMoving || !at.Usable() ||
			!onSurfaceWith(track, input.World.Ownship) || parkedBeside(field, track, places) || queuedAtEnd(field, track, places) {
			continue
		}
		clearance := m.wingClearance(ctx, input, track)
		for i := 0; i+1 < len(places); i++ {
			from, to := field.nodes[places[i]], field.nodes[places[i+1]]
			start := from.Position()
			meters := at.MetersFromSegment(start, to.Position())
			if i == 0 && meters >= at.SurfaceMeters(start) {
				// Behind where the aircraft starts from.
				continue
			}
			if meters < clearance {
				zone := contract.Segment(facility, track.FlightID, from.ID, to.ID)
				zone.Movement = standing
				closed = append(closed, zone)
			}
			if i == 0 || at.SurfaceMeters(start) > mergeWatchMeters {
				continue
			}
			join := contract.Intersection(facility, track.FlightID, places[i-1], from.ID, to.ID)
			if m.goesFirst(ctx, input, track, join) {
				join.Movement = standing
				closed = append(closed, join)
			}
		}
	}
	return closed
}

// goesFirst reports another flight that already holds this junction from a
// different taxiway, to leave it the same way.
func (m *Module) goesFirst(ctx context.Context, input contract.Input, track contract.Track, join contract.SurfaceZone) bool {
	taxiing := m.taxiing(ctx, input)
	if taxiing == nil || track.FlightID == "" {
		return false
	}
	held, _ := taxiing(track.FlightID)
	return slices.ContainsFunc(held, join.Merges)
}

// wingClearance is how far this aircraft's path has to be from another standing
// still.
func (m *Module) wingClearance(ctx context.Context, input contract.Input, track contract.Track) float64 {
	if m.sizes == nil {
		return mergeClearMeters
	}
	mine, _ := m.sizes.AircraftSize(ctx, input.World.Ownship.AircraftType)
	theirs, _ := m.sizes.AircraftSize(ctx, track.AircraftType)
	return max(mergeClearMeters, (mine.WingspanFt+theirs.WingspanFt)*0.3048/2+5)
}

// taxilaneClearances is the wingtip clearance of a taxilane by the widest wing of each Airplane
// Design Group, both in feet: FAA AC 150/5300-13B Change 1, Table 4-1. It is the figure for low
// speed and precise maneuvering, which is what passing one that stands is. A taxiway has more,
// for an aircraft at taxi speed that wanders off the line.
var taxilaneClearances = []struct{ wingspanFt, clearanceFt float64 }{
	{49, 15}, {79, 15.5}, {118, 20}, {171, 26.5}, {214, 28}, {262, 30},
}

// roomToPass is how far this aircraft's path has to be, at the least, from another that stands,
// and false where that is not published for both. Which way the other points is not known, so its
// length counts as well as its wings: it reaches as far as the longer of them on every side.
func (m *Module) roomToPass(ctx context.Context, input contract.Input, track contract.Track) (float64, bool) {
	if m.sizes == nil {
		return 0, false
	}
	mine, known := m.sizes.AircraftSize(ctx, input.World.Ownship.AircraftType)
	theirs, theirsKnown := m.sizes.AircraftSize(ctx, track.AircraftType)
	if !known || !theirsKnown || mine.WingspanFt <= 0 || theirs.WingspanFt <= 0 || theirs.LengthFt <= 0 {
		return 0, false
	}
	clearance, published := taxilaneClearance(max(mine.WingspanFt, theirs.WingspanFt))
	return (mine.WingspanFt/2+max(theirs.WingspanFt, theirs.LengthFt)/2)*0.3048 + clearance, published
}

// taxilaneClearance is the clearance for the wider of two wings, in metres.
func taxilaneClearance(wingspanFt float64) (float64, bool) {
	for _, group := range taxilaneClearances {
		if wingspanFt < group.wingspanFt {
			return group.clearanceFt * 0.3048, true
		}
	}
	return 0, false
}

// alongItsWayDeg is how far off its taxiway one that stands may point and still count as along it.
const alongItsWayDeg = 10.0

// passesItsEnds reports room to pass one that stands along its own way, measured from its nose,
// tail and wingtips with the same published clearance. roomToPass counts its longer half on
// every side. AAL873 pointed at the junction at O'Hare, and half its wing was counted where its
// nose was: that made 0.6 metres too few, and 42 departures stood behind the two.
//
// The next place on its way has to be further off than its nose, and it has to point there, or
// it may stand in a turn with its tail out.
func (m *Module) passesItsEnds(ctx context.Context, input contract.Input, peer joiningPeer, way []geo.Point) bool {
	mine, known := m.sizes.AircraftSize(ctx, input.World.Ownship.AircraftType)
	theirs, theirsKnown := m.sizes.AircraftSize(ctx, peer.track.AircraftType)
	if !known || !theirsKnown || len(peer.way) < 2 {
		return false
	}
	at, half, wing := peer.way[0], theirs.LengthFt*0.3048/2, theirs.WingspanFt*0.3048/2
	clearance, published := taxilaneClearance(max(mine.WingspanFt, theirs.WingspanFt))
	if !published || at.SurfaceMeters(peer.way[1]) <= half {
		return false
	}
	ahead := at.BearingTo(peer.way[1])
	if headingDifference(peer.track.GroundTrackDeg, ahead) > alongItsWayDeg {
		return false
	}
	for _, end := range []geo.Point{
		at.Destination(ahead, half/1852), at.Destination(ahead+180, half/1852), at.Destination(ahead+90, wing/1852), at.Destination(ahead-90, wing/1852),
	} {
		if metersFromWay(end, way) < mine.WingspanFt*0.3048/2+clearance {
			return false
		}
	}
	return true
}

// standingNear adds to some aircraft every other one standing still within reach
// and not parked on a stand.
func standingNear(field *diagram, input contract.Input, already []contract.Track) []contract.Track {
	around := slices.Clone(already)
	ownshipPosition := input.World.Ownship.Position()
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || !standingStill(track, input) ||
			slices.ContainsFunc(already, func(seen contract.Track) bool { return seen.ID == track.ID }) {
			continue
		}
		if ownshipPosition.SurfaceMeters(track.Position()) > rampWatchMeters {
			continue
		}
		if _, parked := field.standAt(contract.AircraftState{
			LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg, OnGround: true,
		}); parked {
			continue
		}
		around = append(around, track)
	}
	return around
}

// watchRamp stops an arrival short of traffic coming out of where it is going,
// and sends it on when that traffic has gone.
//
// The departure goes first, because it has no other way out and the arrival can
// wait short of the lane. The arrival's pavement ahead goes back where the other
// may need it (yieldPavement), and the arrival is sent on once it can take that
// pavement again.
//
// An arrival that has waited its patience and still has traffic in the way is
// routed round it.
//
// A departure is stopped the same way for one thing only: an aircraft standing on its
// route that has none of its own (stranded), as one does that has just left the runway.
// It cannot move until it has the pavement.
func (m *Module) watchRamp(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Taxi == nil ||
		state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" || state.Emergency {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	instruction := *state.Taxi
	remaining, _ := pathAhead(field, input, instruction.Path)
	out, meters, found := m.comingOut(ctx, field, input, instruction, remaining, reportsCount(state.RampHeld != ""))

	if state.RampHeld == "" {
		if !found {
			return contract.Outcome{}, false, nil
		}
		m.yieldPavement(ctx, input, field, instruction.Path, out, false)
		if state.SpacingHeld == out.ID || state.SpacingHeld != "" && holdWaiting(state, input) {
			// Already told to hold, for this aircraft or in words still on their
			// way to the pilot: the hold stands, and only what ends it changes.
			rec.Add(eventSpacingHeld, spacingHeld{TrackID: out.ID, Meters: meters, At: input.Since(), Ramp: true})
			outcome, err := rec.Silent("ground_ramp_held")
			return outcome, true, err
		}
		outcome, err := sayRampHold(rec, input, out, meters)
		return outcome, true, err
	}

	if found {
		outOfPatience := waited(state.RampHeldAt, input, instruction.Inbound) && standingStill(out, input)
		m.yieldPavement(ctx, input, field, instruction.Path, out, outOfPatience)
		if !state.ClearSince.IsZero() {
			// Traffic again, and way is given again.
			notClear(rec, state, input, out, meters, true)
		}
		if holdUnheard(state, input) && ownship.GroundspeedKts > spacingMovingKts {
			outcome, err := sayRampHold(rec, input, out, meters)
			return outcome, true, err
		}
		if outOfPatience {
			if outcome, decided, err := m.reroute(ctx, rec, state, input, destinationSlot(instruction), []contract.Track{out}, "ramp"); decided || err != nil {
				return outcome, true, err
			}
		}
		outcome, err := rec.Silent("ground_ramp_held")
		return outcome, true, err
	}
	if state.ClearSince.IsZero() {
		// Taken when the way clears and not when the aircraft is sent on: it may
		// not have heard the hold yet, and still be rolling.
		reservation, authoritative := m.reserveRoute(ctx, input, m.wayOn(ctx, field, input, instruction.Path), instruction.ReservedTo)
		if authoritative && !reservation.Granted {
			outcome, err := rec.Silent("ground_ramp_held")
			return outcome, true, err
		}
		rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since()})
	}
	if !longClear(rec, state, input) || holdWaiting(state, input) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := sayContinue(rec, state, input, 0)
	return outcome, true, err
}

// sayRampHold is "hold position" for the aircraft given way to. For one that stands in
// the way it keeps the two apart, and does not wait behind routine calls.
func sayRampHold(rec *recorder, input contract.Input, out contract.Track, meters float64) (contract.Outcome, error) {
	outcome, err := sayHold(rec, input, out, meters, true)
	if standingStill(out, input) {
		outcome = contract.Separating(outcome)
	}
	return outcome, err
}

// comingOut is the nearest aircraft an arrival has to give way to: one on the
// stand it was sent to, one coming down its route the other way, or one
// standing on its route ahead that is not queued the same way. A report older than
// oldest does not count. For a departure it is the nearest one stranded.
func (m *Module) comingOut(ctx context.Context, field *diagram, input contract.Input, instruction TaxiInstruction, remaining []string, oldest time.Duration) (contract.Track, float64, bool) {
	ownship := input.World.Ownship
	stand, standKnown := field.nodes[instruction.DestinationNode]
	var nearest contract.Track
	best, found := 0.0, false
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || !onSurfaceWith(track, ownship) {
			continue
		}
		if track.Observed() && !track.Fresh(input.Since(), oldest) {
			continue
		}
		position := contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg, OnGround: true}
		at := position.Position()
		if !at.Usable() {
			continue
		}
		ownshipPosition := ownship.Position()
		meters := ownshipPosition.SurfaceMeters(track.Position())
		if meters > rampWatchMeters {
			continue
		}
		onStand := false
		if at, parked := field.standAt(position); parked && standKnown && at.ID == stand.ID {
			onStand = true
		}
		_, heading, onRoute := placeOnRoute(field, track, remaining)
		if !onStand && !onRoute {
			continue
		}
		stopped := track.Motion != contract.MotionMoving
		if !instruction.Inbound && (meters > strandedWatchMeters || inRunwayQueue(field, instruction, ownship) ||
			!m.stranded(ctx, field, input, track, remaining)) {
			continue
		}
		switch {
		case onStand:
		case track.Observed() && !track.Fresh(input.Since(), trafficFreshness) && behindOnRoute(field, ownship, track, remaining):
			// Whichever way it was moving when it was last seen.
			continue
		case !stopped:
			if track.GroundspeedKts < opposingKts || !opposed(track.GroundTrackDeg, heading) {
				continue
			}
		case parkedBeside(field, track, remaining):
			continue
		case behindOnRoute(field, ownship, track, remaining):
			continue
		case m.goesThisWay(ctx, input, track, remaining) && !m.stranded(ctx, field, input, track, remaining):
			continue
		}
		if !found || meters < best {
			nearest, best, found = track, meters, true
		}
	}
	return nearest, best, found
}

// behindOnRoute reports a target this aircraft has already taxied past: behind
// its tail, and nowhere near any of the route still to go. The part of a route
// not yet passed begins at a place behind the aircraft (pathAhead), so a target
// back there is on it. Where either cannot be told it is not behind.
func behindOnRoute(field *diagram, ownship contract.AircraftState, track contract.Track, path []string) bool {
	here, there := ownship.Position(), track.Position()
	east, north := here.OffsetMeters(there)
	bearing := math.Atan2(east, north) * 180 / math.Pi
	if off := math.Abs(math.Remainder(bearing-ownship.HeadingDeg, 360)); off <= 90 {
		return false
	}
	places := make([]geo.Point, len(path))
	for i, id := range path {
		node := field.nodes[id]
		places[i] = node.Position()
	}
	on, onMeters := -1, float64(pavementMeters)
	for i := 0; i+1 < len(places); i++ {
		if meters := here.MetersFromSegment(places[i], places[i+1]); meters < onMeters {
			on, onMeters = i, meters
		}
	}
	if on < 0 {
		return false
	}
	for i := on; i+1 < len(places); i++ {
		from, to := places[i], places[i+1]
		if there.MetersFromSegment(from, to) > pavementMeters {
			continue
		}
		reached := 0.0
		if i == on {
			reached = metersDown(from, to, here)
		}
		if metersDown(from, to, there) > reached {
			return false
		}
	}
	return true
}

// metersDown is how far down the line from one place to the next a third is,
// negative for one before it starts.
func metersDown(from, to, at geo.Point) float64 {
	east, north := from.OffsetMeters(to)
	length := math.Hypot(east, north)
	if length == 0 {
		return 0
	}
	atEast, atNorth := from.OffsetMeters(at)
	return (atEast*east + atNorth*north) / length
}

// yieldPavement gives back what an aircraft giving way holds ahead of it, where
// the one it gives way to may need it.
//
// One that holds a taxi route on from where it is needs none of it: two routes
// that contend are never both held. Any other is refused its route while this one
// is held, and each would wait for the other. And whatever the other holds,
// none is kept from one still standing there when this aircraft's patience is out:
// it may be waiting for a third that needs this pavement.
func (m *Module) yieldPavement(ctx context.Context, input contract.Input, field *diagram, path []string, to contract.Track, outOfPatience bool) {
	if !outOfPatience && m.hasWayOn(ctx, input, field, to) {
		return
	}
	m.releaseAhead(ctx, input, field, path)
}

// hasWayOn reports a flight holding taxi pavement that leads on from the place
// it is nearest to. One that has given way holds only what leads up to it. What
// cannot be read is no.
func (m *Module) hasWayOn(ctx context.Context, input contract.Input, field *diagram, track contract.Track) bool {
	taxiing := m.taxiing(ctx, input)
	if taxiing == nil || track.FlightID == "" {
		return false
	}
	held, _ := taxiing(track.FlightID)
	at := track.Position()
	nearest, nearestMeters, leadsOn := "", math.MaxFloat64, map[string]bool{}
	for _, zone := range held {
		from, to, segment := zone.Between()
		if zone.Purpose != "taxi" || !segment {
			continue
		}
		if zone.Movement == from {
			from, to = to, from
		}
		leadsOn[from] = true
		for _, id := range []string{from, to} {
			node, known := field.nodes[id]
			if !known {
				continue
			}
			if meters := at.SurfaceMeters(node.Position()); meters < nearestMeters {
				nearest, nearestMeters = id, meters
			}
		}
	}
	return leadsOn[nearest]
}

// releaseAhead gives back the pavement ahead of an aircraft that has stopped
// to give way, keeping what it is standing on.
func (m *Module) releaseAhead(ctx context.Context, input contract.Input, field *diagram, path []string) {
	if m.zones == nil || len(path) < 2 {
		return
	}
	here, ok := progressAlong(field, input.World.Ownship, path)
	if !ok {
		return
	}
	if _, at := placeReached(field, input.World.Ownship, path); !at {
		// Between two places, and it can be hundreds of metres to the next: it keeps
		// the segment it is on.
		here = min(here+1, len(path)-1)
	}
	ahead := contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path[here:])
	behind := map[string]bool{}
	for _, zone := range contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path[:here+1]) {
		behind[zone.Place] = true
	}
	ahead = slices.DeleteFunc(ahead, func(zone contract.SurfaceZone) bool { return behind[zone.Place] })
	if len(ahead) == 0 {
		return
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, placesOf(ahead)...)
}
