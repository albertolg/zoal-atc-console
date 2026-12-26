package ground

import (
	"context"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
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
		if ahead, meters, found := trafficAhead(field, state, input); found && meters < spacingHoldMeters {
			return sayHold(rec, input, ahead, meters, false)
		}
	}
	return rec.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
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
	if own.MetersFromSegment(from, *join) > pavementMeters {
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
		if at.MetersFromSegment(from, *join) < clearance || at.MetersFromSegment(*join, to) < clearance ||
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
			if !known || at.MetersFromSegment(approach, *join) > pavementMeters || own.MetersFromSegment(approach, *join) < clearance {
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
		return holdForTrack(rec, input, peer, join.SurfaceMeters(peer.Position()), false, hold)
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
