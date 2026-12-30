package ground

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// mergeHold is a reported stop on a different entrance to the same junction.
// First is decided from the two reserved routes: the aircraft continuing
// straighter goes first. Equal turns have the same tie-break at both seats.
type mergeHold struct {
	Node  string `json:"node"`
	Peer  string `json:"peer"`
	First bool   `json:"first,omitempty"`
}

const (
	// How far before the junction, along its own route, an aircraft stops for it.
	mergeWatchMeters = 75
	// Centreline clearance for two narrow-bodies, widened for larger types.
	mergeClearMeters = 45.0
)

func canReportTraffic(state State, input contract.Input) bool {
	return state.Taxi != nil && state.Taxi.ReadBack && !state.Taxi.Unspoken && !state.Emergency &&
		!state.HandedToTower && state.AwayAtTower == "" && state.OfferedToTower == "" &&
		state.SpacingHeld == "" && !state.RouteWatch.stopOutstanding() && input.World.Ownship.OnGround
}

func (m *Module) trafficReport(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	field, _ := m.field(ctx, input)
	if field != nil && input.World.Ownship.GroundspeedKts < contract.StoppedBelowKts {
		if peer, merge := m.stoppedAtMerge(ctx, field, state, input); merge != nil {
			own := input.World.Ownship.Position()
			return holdForTrack(rec, input, peer, own.SurfaceMeters(peer.Position()), false, merge)
		}
		order := m.orderAtJoins(ctx, field, state, input)
		if outcome, decided, err := sendFirst(rec, field, state, input, order); decided || err != nil {
			return outcome, err
		}
		if ahead, meters, found := trafficAhead(field, state, order.withoutThem(input)); found && meters < spacingHoldMeters &&
			!inRunwayQueue(field, *state.Taxi, input.World.Ownship) {
			return sayHold(rec, input, ahead, meters, false)
		}
	}
	return rec.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
}

// sendFirst sends on an aircraft whose pilot reported traffic, where the others wait for it,
// whatever its pilot is waiting for. The words name one that stands, so they do not wait long.
func sendFirst(rec *recorder, field *diagram, state State, input contract.Input, order joinOrder) (contract.Outcome, bool, error) {
	if _, meters, found := trafficAhead(field, state, order.withoutThem(input)); !order.goesNow() || found && meters < spacingResumeMeters {
		return contract.Outcome{}, false, nil
	}
	outcome, err := sayContinue(rec, state, input, 0)
	outcome = order.pastHolding(state, outcome)
	if said := outcome.Transmission; said != nil && said.Elements[0].Passing != "" {
		said.StaleAt, said.OwedSince = input.Since().Add(trafficFreshness), state.SentOnOwed
	}
	return outcome, true, err
}

// repeatSendFirst says it again where the channel was busy until the words were too old. The
// pilot has reported once and does not again.
func repeatSendFirst(rec *recorder, field *diagram, state State, input contract.Input, order joinOrder) (contract.Outcome, bool, error) {
	if state.SentOnOwed.IsZero() || state.ResumedID != "" || !canReportTraffic(state, input) {
		return contract.Outcome{}, false, nil
	}
	if input.World.Ownship.GroundspeedKts >= contract.StoppedBelowKts {
		rec.Add(eventSentOnSettled, sentOnSettled{})
		return contract.Outcome{}, false, nil
	}
	return sendFirst(rec, field, state, input, order)
}

// stoppedAtMerge matches the give-way point to two reserved entrances. Both
// aircraft must be stopped short, with room for the other to pass. A queue,
// occupied junction or an ambiguous third target cannot be released this way.
func (m *Module) stoppedAtMerge(ctx context.Context, field *diagram, state State, input contract.Input) (contract.Track, *mergeHold) {
	taxi := state.Taxi
	if m.zones == nil || taxi.Taxi == nil || taxi.Taxi.GiveWayAt == nil {
		return contract.Track{}, nil
	}
	join := taxi.Taxi.GiveWayAt
	own := input.World.Ownship.Position()
	if own.SurfaceMeters(*join) > mergeWatchMeters || !own.Usable() {
		return contract.Track{}, nil
	}
	path := taxi.Path
	i := slices.IndexFunc(path, func(id string) bool {
		node, known := field.nodes[id]
		return known && node.Position() == *join
	})
	if i <= 0 || i+1 >= len(path) {
		return contract.Track{}, nil
	}
	entry, exit := field.nodes[path[i-1]], field.nodes[path[i+1]]
	from, to := entry.Position(), exit.Position()
	myWay, there := wayIn(field, own, path[:i+1])
	if !there {
		return contract.Track{}, nil
	}
	mine := contract.Intersection(input.Station.Facility, input.Flight.ID, path[i-1], path[i], path[i+1])
	myTurn := headingDifference(from.BearingTo(*join), join.BearingTo(to))
	var peer contract.Track
	var hold *mergeHold
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || !track.OnGround || join.SurfaceMeters(track.Position()) > mergeWatchMeters {
			continue
		}
		at := track.Position()
		if hold != nil || track.FlightID == "" || !track.Identified() || !track.Fresh(input.Since(), trafficFreshness) ||
			track.Motion != contract.MotionStopped || track.Class == contract.TrackStaleParticipant {
			return contract.Track{}, nil
		}
		clearance := mergeClearMeters
		if m.sizes != nil {
			mine, _ := m.sizes.AircraftSize(ctx, input.World.Ownship.AircraftType)
			theirs, _ := m.sizes.AircraftSize(ctx, track.AircraftType)
			clearance = max(clearance, (mine.WingspanFt+theirs.WingspanFt)*0.3048/2+5)
		}
		if metersFromWay(at, myWay) < clearance || at.MetersFromSegment(*join, to) < clearance ||
			own.MetersFromSegment(*join, to) < clearance {
			return contract.Track{}, nil
		}
		held, err := m.zones.Held(ctx, mine.Facility, track.FlightID)
		if err != nil {
			return contract.Track{}, nil
		}
		for _, zone := range held {
			if zone.Purpose != "taxi" || !mine.Merges(zone) {
				continue
			}
			entry, _, _ := strings.Cut(zone.Movement, ">")
			node, known := field.nodes[entry]
			approach := node.Position()
			if !known {
				continue
			}
			theirWay, there := wayIn(field, at, heldWayTo(held, entry, path[i]))
			if !there || metersFromWay(own, theirWay) < clearance {
				continue
			}
			turn := headingDifference(approach.BearingTo(*join), join.BearingTo(to))
			peer, hold = track, &mergeHold{Node: path[i], Peer: track.FlightID,
				First: myTurn < turn || myTurn == turn && input.Flight.ID < track.FlightID}
			break
		}
		if hold == nil {
			return contract.Track{}, nil
		}
	}
	return peer, hold
}

// wayIn is what an aircraft at a place still has to taxi of a route that ends at
// a junction, from the start of the segment it is on, and false where it is not
// on the route within mergeWatchMeters of the junction. The last segment can be
// shorter than the distance an aircraft stops at: AAL2419 stood 70 metres from
// its junction at O'Hare, and the last segment was 21.
func wayIn(field *diagram, at geo.Point, path []string) ([]geo.Point, bool) {
	if len(path) == 0 {
		return nil, false
	}
	last, known := field.nodes[path[len(path)-1]]
	if !known {
		return nil, false
	}
	way, beyond := []geo.Point{last.Position()}, 0.0
	for i := len(path) - 2; i >= 0 && beyond <= mergeWatchMeters; i-- {
		node, known := field.nodes[path[i]]
		if !known {
			return nil, false
		}
		from, to := node.Position(), way[0]
		way = slices.Insert(way, 0, from)
		if at.MetersFromSegment(from, to) <= pavementMeters && beyond+at.SurfaceMeters(to) <= mergeWatchMeters {
			return way, true
		}
		beyond += from.SurfaceMeters(to)
	}
	return nil, false
}

// metersFromWay is how far a place is from the nearest point of a way.
func metersFromWay(at geo.Point, way []geo.Point) float64 {
	nearest := math.Inf(1)
	for i := 1; i < len(way); i++ {
		nearest = min(nearest, at.MetersFromSegment(way[i-1], way[i]))
	}
	return nearest
}

// heldWayTo is another flight's route up to a junction it enters from entry, as
// far back as the pavement it holds tells.
func heldWayTo(held []contract.SurfaceZone, entry, junction string) []string {
	path := []string{entry, junction}
	for len(path) <= len(held) {
		before := ""
		for _, zone := range held {
			at, intersection := zone.At()
			in, out, _ := strings.Cut(zone.Movement, ">")
			if intersection && zone.Purpose == "taxi" && at == path[0] && out == path[1] {
				before = in
			}
		}
		if before == "" {
			break
		}
		path = slices.Insert(path, 0, before)
	}
	return path
}

// watchMerge keeps the hold on the named crossing traffic even while it is
// abeam. The yielding flight publishes its readback on the shared surface
// authority so another console can act on it. The mark expires if observations
// stop. It only speaks for this junction and this pair of flights.
func (m *Module) watchMerge(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input) (contract.Outcome, error) {
	hold := state.Merge
	node, known := field.nodes[hold.Node]
	if !known || m.zones == nil || state.Emergency || state.RouteWatch.stopOutstanding() {
		return rec.Silent("ground_merge_held")
	}
	join := node.Position()
	peer, found := trackOf(input, hold.Peer)
	present := found && peer.OnGround && currentEnough(peer, input, lastSeenCounts) && join.SurfaceMeters(peer.Position()) <= spacingHoldMeters
	if present && holdUnheard(state, input) {
		outcome, err := holdForTrack(rec, input, peer, join.SurfaceMeters(peer.Position()), false, hold)
		return contract.Separating(outcome), err
	}
	place := "holding for merge:" + hold.Node
	if !present {
		// Once the other aircraft has cleared the junction ordinary following
		// distance on the exit still applies.
		_, meters, ahead := trafficAhead(field, state, input)
		if ahead && meters < spacingResumeMeters {
			if !state.ClearSince.IsZero() {
				rec.Add(eventSpacingHeld, spacingHeld{TrackID: state.SpacingHeld, At: state.SpacingHeldAt, Merge: hold})
			}
			return rec.Silent("ground_merge_exit_occupied")
		}
		if longClear(rec, state, input) && !holdWaiting(state, input) {
			if err := m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, place); err != nil {
				return rec.Silent("ground_merge_held")
			}
			return sayContinue(rec, state, input, meters)
		}
		return rec.Silent("ground_merge_waiting_for_room")
	}
	if !state.ClearSince.IsZero() {
		rec.Add(eventSpacingHeld, spacingHeld{TrackID: state.SpacingHeld, At: state.SpacingHeldAt, Merge: hold})
	}
	if !state.HoldReadBack || input.World.Ownship.GroundspeedKts >= contract.StoppedBelowKts {
		return rec.Silent("ground_merge_awaiting_hold_readback")
	}
	_, current := m.stoppedAtMerge(ctx, field, state, input)
	if current == nil || *current != *hold {
		return rec.Silent("ground_merge_held")
	}
	if !hold.First {
		reservation, err := m.zones.Reserve(ctx, []contract.SurfaceZone{{Facility: input.Station.Facility, FlightID: input.Flight.ID,
			Place: place, Movement: hold.Peer, Purpose: "holding", Until: input.Since().Add(trafficFreshness)}})
		if err != nil {
			return contract.Outcome{}, err
		}
		if !reservation.Granted {
			return rec.Silent("ground_merge_held")
		}
		return rec.Silent("ground_merge_giving_way")
	}
	claims, err := m.zones.Held(ctx, input.Station.Facility, hold.Peer)
	if err != nil || !slices.ContainsFunc(claims, func(z contract.SurfaceZone) bool {
		return z.Place == place && z.Movement == input.Flight.ID && z.Until.After(input.Since())
	}) {
		return rec.Silent("ground_merge_awaiting_other_hold")
	}
	outcome, err := sayContinue(rec, state, input, 0)
	if outcome.Transmission != nil {
		element := &outcome.Transmission.Elements[0]
		element.GiveWayAt, element.Passing = &join, hold.Peer
		outcome.Transmission.StaleAt = input.Since().Add(trafficFreshness)
	}
	return outcome, err
}
