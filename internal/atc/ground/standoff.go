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
// would say it, so the route can be planned again from where the aircraft is.
func destinationSlot(instruction TaxiInstruction) string {
	destination := strings.TrimSpace(instruction.Destination)
	if !instruction.DestinationRunway {
		return destination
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
// place before the one it is nearest, as the pavement it still holds is.
func pathAhead(field *diagram, input contract.Input, path []string) []string {
	if here, ok := progressAlong(field, input.World.Ownship, path); ok && here >= 1 {
		return path[here-1:]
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
	trial := &recorder{}
	trial.Add(eventTaxiRerouted, taxiRerouted{Around: names, Why: why})
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1,
		Slots: contract.Slots{"destination": destination}}
	outcome, err := m.taxiAround(ctx, trial, state, input, judged, amendment{Reason: routeAmendedWords(), Around: obstacles})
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
// however long it takes.
func (m *Module) breakHeadOn(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Taxi == nil || state.SpacingHeld == "" || state.RampHeld != "" || !state.ClearSince.IsZero() ||
		state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" || state.Emergency {
		return contract.Outcome{}, false, nil
	}
	if !waited(state.SpacingHeldAt, input, state.Taxi.Inbound) ||
		input.World.Ownship.GroundspeedKts > spacingMovingKts {
		return contract.Outcome{}, false, nil
	}
	ahead, seen := trackWithID(input, state.SpacingHeld)
	if !seen || !standingStill(ahead, input) {
		return contract.Outcome{}, false, nil
	}
	if m.goesThisWay(ctx, input, ahead, pathAhead(field, input, state.Taxi.Path)) {
		return contract.Outcome{}, false, nil
	}
	return m.reroute(ctx, rec, state, input, destinationSlot(*state.Taxi), []contract.Track{ahead}, "head_on")
}

// mostRefusals is how many aircraft standing in the way one new route is planned
// round, each found by the route that went round the ones before it.
const mostRefusals = 6

// rerouteHeld routes a taxi held for traffic round the aircraft standing in the
// way, once the hold has lasted long enough to say they are not going.
// resumeHeldTaxi covers a way that clears; this covers one that does not.
//
// It goes round the aircraft that refuse the route, wherever they stand. Where that
// finds nothing it goes round everything standing still within reach and not parked
// on a stand as well, for a route refused for another reason.
func (m *Module) rerouteHeld(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	request := state.openTaxiConversation(input.Since())
	if request == nil || strings.TrimSpace(request.Destination) == "" {
		return contract.Outcome{}, false, nil
	}
	if !waited(request.UpdatedAt, input, false) {
		return contract.Outcome{}, false, nil
	}
	field, _ := m.field(ctx, input)
	if field == nil {
		return contract.Outcome{}, false, nil
	}
	refusing, err := m.refusing(ctx, state, input, request.Destination)
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if outcome, decided, err := m.reroute(ctx, &recorder{}, state, input, request.Destination, refusing, "held"); decided || err != nil {
		return outcome, decided, err
	}
	return m.reroute(ctx, &recorder{}, state, input, request.Destination, standingNear(field, input, refusing), "held")
}

// refusing is the aircraft standing where this taxi's route goes, and where the
// route round those goes, until one is found that nobody stands on.
func (m *Module) refusing(ctx context.Context, state State, input contract.Input, destination string) ([]contract.Track, error) {
	var around []contract.Track
	var obstacles []geo.Point
	judged := judgement{Intent: intentTaxiRequest, Confidence: 1, Slots: contract.Slots{"destination": destination}}
	for len(around) < mostRefusals {
		outcome, err := m.taxiAround(ctx, &recorder{}, state, input, judged, amendment{Around: obstacles})
		if err != nil {
			return nil, err
		}
		track, found := refusedFor(outcome, input)
		if !found || slices.ContainsFunc(around, func(seen contract.Track) bool { return seen.ID == track.ID }) {
			break
		}
		around = append(around, track)
		obstacles = append(obstacles, track.Position())
	}
	return around, nil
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
// wait short of the lane. The arrival's pavement ahead goes back while it
// waits: a departure is refused a route over pavement an arrival holds the
// other way, and each would wait for the other. The arrival is sent on once it
// can take that pavement again.
//
// An arrival that has waited its patience and still has traffic in the way is
// routed round it.
func (m *Module) watchRamp(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.Taxi == nil || !state.Taxi.Inbound ||
		state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" || state.Emergency {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownship.OnGround || !ownshipPosition.Usable() {
		return contract.Outcome{}, false, nil
	}
	instruction := *state.Taxi
	remaining := pathAhead(field, input, instruction.Path)
	out, meters, found := m.comingOut(ctx, field, input, instruction, remaining, reportsCount(state.RampHeld != ""))

	if state.RampHeld == "" {
		if !found {
			return contract.Outcome{}, false, nil
		}
		m.releaseAhead(ctx, input, field, instruction.Path)
		if state.SpacingHeld == out.ID || state.SpacingHeld != "" && holdWaiting(state, input) {
			// Already told to hold, for this aircraft or in words still on their
			// way to the pilot: the hold stands, and only what ends it changes.
			rec.Add(eventSpacingHeld, spacingHeld{TrackID: out.ID, Meters: meters, At: input.Since(), Ramp: true})
			outcome, err := rec.Silent("ground_ramp_held")
			return outcome, true, err
		}
		outcome, err := sayHold(rec, input, out, meters, true)
		return outcome, true, err
	}

	if found {
		if !state.ClearSince.IsZero() {
			// Traffic again, and way is given again.
			m.releaseAhead(ctx, input, field, instruction.Path)
			notClear(rec, state, input, out, meters, true)
		}
		if holdUnheard(state, input) && ownship.GroundspeedKts > spacingMovingKts {
			outcome, err := sayHold(rec, input, out, meters, true)
			return outcome, true, err
		}
		if waited(state.RampHeldAt, input, true) && standingStill(out, input) {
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
		reservation, authoritative := m.reserveRoute(ctx, input, remaining, instruction.ReservedTo)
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

// comingOut is the nearest aircraft an arrival has to give way to: one on the
// stand it was sent to, one coming down its route the other way, or one
// standing on its route ahead that is not queued the same way. A report older than
// oldest does not count.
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
		case m.goesThisWay(ctx, input, track, remaining):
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
