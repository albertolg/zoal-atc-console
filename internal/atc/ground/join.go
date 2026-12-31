package ground

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

const (
	// joinStopMeters is how far before a junction the second aircraft stops. It is
	// outside what the first needs to pass, and outside the distance from which a pilot
	// who gives way there still waits for it.
	joinStopMeters = 65.0
	// joinStopSeconds is from Ground seeing that an aircraft has to stop until it has:
	// the words, the pilot and the brakes. SWA2104 took thirteen at Denver.
	joinStopSeconds = 15.0
	// joinClaimSeconds is how much sooner than that an aircraft asks to be first, or is told
	// to stop for one that stands. A quarter of the pilots at Denver took longer than
	// joinStopSeconds, and a tenth longer than both together.
	joinClaimSeconds = 8.0
	// joinWatchMeters is how far from the junction another aircraft counts, which at taxi
	// speed is about as long as one told to go takes to be through.
	joinWatchMeters = 500.0
	// joinGivesWayMeters is the distance from which a pilot giving way waits for one still
	// coming.
	joinGivesWayMeters = 300.0
	// joinGoSeconds is from Ground sending an aircraft that stands until it moves, on a busy
	// frequency. SKW5267 took thirty at Denver.
	joinGoSeconds = 30.0
	// joinRollSeconds is how far on one that has yet to stop is counted to be.
	joinRollSeconds = 3.0
)

// joining is a junction ahead that another aircraft comes to from another side and
// leaves the same way.
type joining struct {
	node string
	// meters is how far it is along the route, and negative once it is behind.
	meters float64
	peers  []joiningPeer
}

type joiningPeer struct {
	track contract.Track
	// way is what it still has to taxi to the junction and out of it, and meters how far the
	// junction is.
	way    []geo.Point
	meters float64
	// first is that it has taken the junction.
	first bool
}

// joinOrder is who goes first at the junctions ahead: the aircraft this one goes before,
// and the one it waits for, with how far before the junction it still is.
type joinOrder struct {
	before []contract.Track
	// beforeMeters is how far the nearest junction it goes first at still is.
	beforeMeters float64
	waitFor      *contract.Track
	meters       float64
	// locked is that neither has room to pass the other. One that only waits for its turn
	// has left the other room, and is in a queue.
	locked bool
	// node is the junction it waits at, and passes those standing in its way there that it has
	// room to pass all the same.
	node   string
	passes []junctionPair
	// taker is the one it waits for, where that one has taken the junction.
	taker *joiningPeer
}

// withoutThem is the picture without the aircraft this one goes before. They stop for
// this one, so it does not stop for them.
func (o *joinOrder) withoutThem(input contract.Input) contract.Input {
	if len(o.before) > 0 {
		input.World.Tracks = slices.DeleteFunc(slices.Clone(input.World.Tracks), func(track contract.Track) bool {
			return slices.ContainsFunc(o.before, func(second contract.Track) bool { return second.ID == track.ID })
		})
	}
	return input
}

// standAtJoin is the junctions on a new route, nearer than the aircraft it follows, where
// another stands so that this one has no room to pass. Its pilot is told to give way there,
// and stops short without a further word. A "hold position" can come too late: SWA1661
// taxied 200 metres at Denver before it heard one, up to UAL405, and neither could pass.
func (m *Module) standAtJoin(ctx context.Context, field *diagram, input contract.Input, path []string, merging []contract.SurfaceZone, leader contract.Track) []contract.SurfaceZone {
	own := input.World.Ownship.Position()
	return slices.DeleteFunc(slices.Clone(merging), func(zone contract.SurfaceZone) bool {
		node, isPoint := zone.At()
		track, seen := trackOf(input, zone.FlightID)
		i := slices.Index(path, node)
		if !isPoint || !seen || i < 1 || i+1 >= len(path) || track.ID == leader.ID ||
			track.Motion != contract.MotionStopped || !currentEnough(track, input, reportsCount(false)) {
			return true
		}
		junction, exit := field.nodes[node], field.nodes[path[i+1]]
		in, there := wayTo(field, own, path[:i+1], path[i+1])
		if !there || metersAlong(in) <= joinStopMeters {
			return true
		}
		if _, _, before := placeOnRoute(field, leader, path[:i+1]); before {
			return true
		}
		at := track.Position()
		return at.SurfaceMeters(junction.Position()) > joinStopMeters ||
			metersFromWay(at, append(in, exit.Position())) >= m.wingClearance(ctx, input, track)
	})
}

// goesNow reports an aircraft standing at a junction it is first at, with the others
// standing clear of it.
func (o *joinOrder) goesNow() bool {
	return o.waitFor == nil && len(o.before) > 0 && o.beforeMeters <= mergeWatchMeters && !slices.ContainsFunc(o.before, func(second contract.Track) bool {
		return second.Motion == contract.MotionMoving
	})
}

// orderAtJoins settles which of the aircraft bound for one junction from different sides
// goes first. Each sees the other ahead of it, and held for each other they never move.
//
// The first is the one that takes the junction from the shared authority, so two consoles
// cannot both send one. It asks while it can still stop, and only where the others leave it
// room to pass. One that finds it taken stops short of the junction (stopForJoin).
func (m *Module) orderAtJoins(ctx context.Context, field *diagram, state State, input contract.Input) joinOrder {
	var order joinOrder
	if m.zones == nil || state.Taxi == nil || state.HandedToTower || state.AwayAtTower != "" || state.OfferedToTower != "" ||
		state.Emergency || state.RampHeld != "" || !input.World.Ownship.OnGround ||
		inRunwayQueue(field, *state.Taxi, input.World.Ownship) {
		return order
	}
	for _, join := range m.joinsAhead(ctx, field, *state.Taxi, input) {
		place := contract.SurfaceZone{Facility: input.Station.Facility, FlightID: input.Flight.ID, Place: firstThrough + join.node,
			Movement: input.Flight.ID, Purpose: "holding", Until: input.Since().Add(trafficFreshness)}
		waitFor, locked := m.goesBefore(ctx, field, state, input, join)
		if waitFor != nil || heldBehindAnother(field, state, input, join) {
			_ = m.zones.Release(ctx, place.Facility, place.FlightID, place.Place)
		} else if reservation, err := m.zones.Reserve(ctx, []contract.SurfaceZone{place}); err == nil && reservation.Granted {
			if len(order.before) == 0 {
				order.beforeMeters = join.meters
			}
			for _, peer := range join.peers {
				order.before = append(order.before, peer.track)
				if pair := m.passes(ctx, field, state, input, join, peer); pair != nil {
					order.passes = append(order.passes, *pair)
				}
			}
		}
		if waitFor != nil && order.waitFor == nil && join.meters > 0 {
			order.waitFor, order.meters, order.locked, order.node = waitFor, join.meters, locked, join.node
			if at := slices.IndexFunc(join.peers, func(peer joiningPeer) bool { return peer.first && peer.track.ID == waitFor.ID }); at >= 0 {
				order.taker = &join.peers[at]
			}
		}
	}
	return order
}

// firstThrough names a junction as taken by the aircraft that goes first there.
const firstThrough = "first through:"

// goesBefore is the aircraft this one waits for at a junction, and nil for none: one that
// has taken it, one still coming that this one was told to give way to, one that gets there
// before this one is through (getsThereFirst), or one with no room to pass it, by both wings. The second return is that this one leaves it no room either.
func (m *Module) goesBefore(ctx context.Context, field *diagram, state State, input contract.Input, join joining) (*contract.Track, bool) {
	node := field.nodes[join.node]
	way := wayThrough(field, state, input, join)
	givesWay := state.Taxi.Taxi != nil && state.Taxi.Taxi.GiveWayAt != nil && *state.Taxi.Taxi.GiveWayAt == node.Position() && join.meters > 0
	// One that rolls and would stop in the way of the other goes first instead, where it is
	// through before the other gets there (getsThereFirst). The other can still stop with room.
	tooLate := input.World.Ownship.GroundspeedKts > spacingMovingKts && join.meters <= stopsWithin(input.World.Ownship)
	for _, peer := range join.peers {
		rolls := 0.0
		if peer.track.Motion == contract.MotionMoving {
			rolls = joinRollSeconds * peer.track.GroundspeedKts * metersPerSecondPerKnot
		}
		if peer.first || givesWay && !tooLate && rolls > 0 && peer.track.GroundspeedKts > spacingMovingKts && peer.meters <= joinGivesWayMeters ||
			getsThereFirst(input.World.Ownship, join, peer) ||
			metersFromWay(peer.track.Position(), way) < m.wingClearance(ctx, input, peer.track)+rolls &&
				m.passes(ctx, field, state, input, join, peer) == nil {
			return &peer.track, !peer.first && metersFromWay(input.World.Ownship.Position(), peer.way) < m.wingClearance(ctx, input, peer.track)
		}
	}
	return nil, false
}

// wayThrough is what this aircraft still has to taxi to a junction and out of it.
func wayThrough(field *diagram, state State, input contract.Input, join joining) []geo.Point {
	at := slices.Index(state.Taxi.Path, join.node)
	way, _ := wayTo(field, input.World.Ownship.Position(), state.Taxi.Path[:at+1], state.Taxi.Path[at+1])
	if way == nil {
		way = []geo.Point{input.World.Ownship.Position()}
	}
	exit := field.nodes[state.Taxi.Path[at+1]]
	return append(way, exit.Position())
}

// passes is the way out for two that stand in each other's way at a junction, nearer than
// wingClearance: the one that has room to pass the other by the published clearance is sent on,
// and the other stays. It is nil where either rolls, before the hold has lasted this
// aircraft's patience, and where there is no such room. Once sent, it is not stopped again
// for the same aircraft while that one stands.
func (m *Module) passes(ctx context.Context, field *diagram, state State, input contract.Input, join joining, peer joiningPeer) *junctionPair {
	way := wayThrough(field, state, input, join)
	at := metersFromWay(peer.track.Position(), way)
	inEachOthersWay := at < m.wingClearance(ctx, input, peer.track) &&
		metersFromWay(input.World.Ownship.Position(), peer.way) < m.wingClearance(ctx, input, peer.track)
	stands := state.SpacingHeld != "" && waited(state.SpacingHeldAt, input, state.Taxi.Inbound) &&
		input.World.Ownship.GroundspeedKts < contract.StoppedBelowKts
	if peer.track.Motion != contract.MotionStopped || !slices.Contains(state.Passes, peer.track.ID) && !(stands && inEachOthersWay) {
		return nil
	}
	if room, known := m.roomToPass(ctx, input, peer.track); !known || at < room && !m.passesItsEnds(ctx, input, peer, way) {
		return nil
	}
	return &junctionPair{TrackID: peer.track.ID, Traffic: peer.track.Callsign, Node: join.node}
}

// getsThereFirst reports another aircraft still rolling that would be at the junction before
// this one is through. Deciding that it holds does not stop it: the words wait for the
// channel, and SKW5315 taxied 360 metres at Denver before it heard them. So one that stands is
// not sent past it, and one that rolls stops while it can.
func getsThereFirst(ownship contract.AircraftState, join joining, peer joiningPeer) bool {
	if peer.track.Motion != contract.MotionMoving || peer.track.GroundspeedKts <= spacingMovingKts {
		return false
	}
	through := (join.meters + mergeClearMeters) / (max(ownship.GroundspeedKts, usualTaxiKts) * metersPerSecondPerKnot)
	if ownship.GroundspeedKts <= spacingMovingKts {
		through += joinGoSeconds
	} else if join.meters <= joinStopMeters || join.meters > stopsWithin(ownship) {
		// Too late to stop short of it, or still time to see whether the other does.
		return false
	}
	return peer.meters/(peer.track.GroundspeedKts*metersPerSecondPerKnot) < through
}

// stopsWithin is how far before a junction an aircraft has to be told to stop.
func stopsWithin(ownship contract.AircraftState) float64 {
	return joinStopMeters + ownship.GroundspeedKts*metersPerSecondPerKnot*joinStopSeconds
}

// heldBehindAnother reports an aircraft held for one that is still ahead of it and not bound
// for this junction from another side. It does not keep the junction from those that could go.
func heldBehindAnother(field *diagram, state State, input contract.Input, join joining) bool {
	if state.SpacingHeld == "" {
		return false
	}
	var peers joinOrder
	for _, peer := range join.peers {
		peers.before = append(peers.before, peer.track)
	}
	_, meters, ahead := trafficAhead(field, state, peers.withoutThem(input))
	return ahead && meters < spacingResumeMeters
}

const metersPerSecondPerKnot = 1852.0 / 3600

// joinsAhead is the junctions near enough to settle, and the aircraft bound for each from
// another side. The one this aircraft is just past counts until its tail is clear.
func (m *Module) joinsAhead(ctx context.Context, field *diagram, taxi TaxiInstruction, input contract.Input) []joining {
	own := input.World.Ownship.Position()
	here, known := progressAlong(field, input.World.Ownship, taxi.Path)
	if !known {
		return nil
	}
	speed := max(input.World.Ownship.GroundspeedKts, usualTaxiKts) * metersPerSecondPerKnot
	near := joinStopMeters + (joinStopSeconds+joinClaimSeconds)*speed
	var joins []joining
	for i := max(1, here-3); i+1 < len(taxi.Path); i++ {
		if taxi.Path[i] == taxi.ReservedTo {
			break
		}
		node := field.nodes[taxi.Path[i]]
		meters := -own.SurfaceMeters(node.Position())
		if way, before := wayTo(field, own, taxi.Path[:i+1], taxi.Path[i+1]); before {
			meters = metersAlong(way)
		}
		if meters > near {
			break
		}
		if meters > -mergeClearMeters {
			joins = append(joins, joining{node: taxi.Path[i], meters: meters})
		}
	}
	if len(joins) == 0 {
		return nil
	}
	for _, track := range input.World.Tracks {
		if track.FlightID == "" || track.FlightID == input.Flight.ID || !track.OnGround || !track.Identified() ||
			!currentEnough(track, input, reportsCount(true)) || own.SurfaceMeters(track.Position()) > near+joinWatchMeters {
			continue
		}
		held, err := m.zones.Held(ctx, input.Station.Facility, track.FlightID)
		if err != nil {
			continue
		}
		for i := range joins {
			if way, bound := boundFor(field, held, track, taxi.Path, joins[i].node, input); bound {
				first := slices.ContainsFunc(held, func(zone contract.SurfaceZone) bool {
					return zone.Place == firstThrough+joins[i].node && zone.Until.After(input.Since())
				})
				joins[i].peers = append(joins[i].peers, joiningPeer{track: track, way: way, meters: metersAlong(way[:len(way)-1]), first: first})
			}
		}
	}
	return slices.DeleteFunc(joins, func(join joining) bool { return len(join.peers) == 0 })
}

// usualTaxiKts is the speed an aircraft standing still is counted at.
const usualTaxiKts = 15.0

// boundFor is the way through a junction of another aircraft near it, by the pavement it
// holds, that enters from another side than this path does and leaves the same way.
func boundFor(field *diagram, held []contract.SurfaceZone, track contract.Track, path []string, node string, input contract.Input) ([]geo.Point, bool) {
	at := slices.Index(path, node)
	mine := contract.Intersection(input.Station.Facility, input.Flight.ID, path[at-1], node, path[at+1])
	for _, zone := range held {
		if zone.Purpose != "taxi" || !mine.Merges(zone) {
			continue
		}
		entry, _, _ := strings.Cut(zone.Movement, ">")
		way, there := wayTo(field, track.Position(), heldWayTo(held, entry, node), path[at+1])
		if there && metersAlong(way) <= joinWatchMeters {
			exit := field.nodes[path[at+1]]
			return append(way, exit.Position()), true
		}
	}
	return nil, false
}

// wayTo is the way still to taxi to the junction a path ends at, from where an aircraft is
// abeam it, and false for one that is not on it or has passed the junction. One nearer to the
// way out has passed it: where a route turns back on itself, the way in is close beside it.
func wayTo(field *diagram, at geo.Point, path []string, exit string) ([]geo.Point, bool) {
	places := make([]geo.Point, 0, len(path))
	for _, id := range path {
		node, known := field.nodes[id]
		if !known {
			return nil, false
		}
		places = append(places, node.Position())
	}
	on, onMeters := -1, float64(pavementMeters)
	for i := 0; i+1 < len(places); i++ {
		// The later of two equally near: an aircraft at a corner has reached it.
		if meters := at.MetersFromSegment(places[i], places[i+1]); meters <= onMeters {
			on, onMeters = i, meters
		}
	}
	if on < 0 {
		return nil, false
	}
	junction := len(places) - 1
	if on == junction-1 && metersDown(places[on], places[junction], at) >= places[on].SurfaceMeters(places[junction]) {
		return nil, false
	}
	if out, known := field.nodes[exit]; known && at.MetersFromSegment(places[junction], out.Position()) < onMeters {
		return nil, false
	}
	return append([]geo.Point{at}, places[on+1:]...), true
}

func metersAlong(way []geo.Point) float64 {
	meters := 0.0
	for i := 1; i < len(way); i++ {
		meters += way[i-1].SurfaceMeters(way[i])
	}
	return meters
}

// stopForJoin stops an aircraft that goes second far enough before the junction for the
// first to pass, and keeps it there until the first is through. It ends as any hold for
// spacing does.
func stopForJoin(rec *recorder, state State, input contract.Input, order joinOrder) (contract.Outcome, bool, error) {
	speed := input.World.Ownship.GroundspeedKts
	ownship := input.World.Ownship.Position()
	meters := ownship.SurfaceMeters(order.waitFor.Position())
	if state.SpacingHeld != "" {
		notClear(rec, state, input, *order.waitFor, meters, false)
		if !holdUnheard(state, input) {
			return contract.Outcome{}, false, nil
		}
	}
	// One still rolling may be through before this one has to stop. One that stands is not.
	early := order.waitFor.Motion == contract.MotionMoving && order.meters > stopsWithin(input.World.Ownship) &&
		(order.taker == nil || throughBefore(*order.taker, input.World.Ownship, order.meters-joinStopMeters))
	if (speed <= spacingMovingKts || early) && !startsIntoTheirWay(state, input, order) {
		return contract.Outcome{}, false, nil
	}
	outcome, err := sayHold(rec, input, *order.waitFor, meters, false)
	// Two that would meet: said ahead of routine calls, and not once it is too late to stop.
	outcome = whileItFits(outcome, state, input, *order.waitFor, order.meters-mergeClearMeters)
	return contract.Separating(outcome), true, err
}

// throughBefore reports that the one that has taken the junction is out of it by the time this
// aircraft has gone so far, both at the speed they have.
func throughBefore(taker joiningPeer, ownship contract.AircraftState, meters float64) bool {
	return (taker.meters+mergeClearMeters)*ownship.GroundspeedKts < meters*taker.track.GroundspeedKts
}

// startsIntoTheirWay reports an aircraft that has yet to move on its taxi, or to go on after a
// hold, with the junction taken by another that is coming, and its start so near that one's way that it could not stop
// clear of it once it rolls. Its stop is said with its taxi, or with its "continue taxi".
func startsIntoTheirWay(state State, input contract.Input, order joinOrder) bool {
	if input.World.Ownship.GroundspeedKts > spacingMovingKts || state.SpacingHeld != "" || order.taker == nil ||
		order.waitFor.Motion != contract.MotionMoving ||
		state.ResumedID == "" && state.Taxi.Heard && input.Since().Sub(state.Taxi.IssuedAt) > joinGoSeconds*time.Second {
		return false
	}
	return metersFromWay(input.World.Ownship.Position(), order.taker.way) < mergeClearMeters+joinStopSeconds*usualTaxiKts*metersPerSecondPerKnot
}

// pastHolding names, in a "continue taxi" for an aircraft told to give way at a junction it is
// now first at, the one that stands there for it. Its pilot goes on giving way to whoever is
// near the junction otherwise, and the other stands there because of this one.
func (o *joinOrder) pastHolding(state State, outcome contract.Outcome) contract.Outcome {
	said, taxi := outcome.Transmission, state.Taxi
	if said == nil || len(said.Elements) != 1 || said.Elements[0].Kind != contract.ElementContinueTaxi || o.waitFor != nil ||
		taxi == nil || taxi.Taxi == nil || taxi.Taxi.GiveWayAt == nil || state.ResumedMerge != nil {
		return outcome
	}
	at, nearest := *taxi.Taxi.GiveWayAt, math.Inf(1)
	for _, second := range o.before {
		if meters := at.SurfaceMeters(second.Position()); second.Motion == contract.MotionStopped && second.FlightID != "" && meters < nearest {
			said.Elements[0].GiveWayAt, said.Elements[0].Passing, nearest = &at, second.FlightID, meters
		}
	}
	return outcome
}

// noteLocked records, once for each hold, that this aircraft is sent past one standing in its
// way at a junction, or that the two stand in each other's way and no way out was found.
// breakHeadOn has looked for another way by then.
func noteLocked(rec *recorder, state State, input contract.Input, order joinOrder) {
	for _, pair := range order.passes {
		if !slices.Contains(state.Passes, pair.TrackID) {
			rec.Add(eventPassesStanding, pair)
		}
	}
	if order.waitFor != nil && order.locked && state.SpacingHeld != "" && state.LockedWith != order.waitFor.ID &&
		waited(state.SpacingHeldAt, input, state.Taxi.Inbound) && standingStill(*order.waitFor, input) &&
		input.World.Ownship.GroundspeedKts < contract.StoppedBelowKts {
		rec.Add(eventLockedAtJunction, junctionPair{TrackID: order.waitFor.ID, Traffic: order.waitFor.Callsign, Node: order.node})
	}
}
