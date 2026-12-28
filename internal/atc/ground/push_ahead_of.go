package ground

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A push out in front of a taxi going its way.
//
// A push holds the junction its nose is left pointing at against everybody, so a
// taxi on its way through that junction kept the push at its gate, however far off
// it was and though it was going the push's own way (docs/ground.md, G119). Such a
// push may go first where all of this is true:
//
//   - every taxi refusing it comes over the end of the push and leaves the junction
//     the way the push will, so it is behind the pushed aircraft and never opposite;
//   - each is far enough off for the push to be out on the taxiway before it is near;
//   - the whole way to the runway is free of anybody going another way. The taxi
//     behind waits for the pushed aircraft, so that one may not be left waiting for it.
//
// The taxi behind is stopped short of the push until the pushed aircraft has its own
// taxi (keepSpacing), begun or not. Any other taxi asked for meanwhile is refused the
// junction, as it is by every push (notPastAPush).
const (
	// pushStartsWithin is how long after its approval a push has begun: 36 seconds
	// for nine in ten at a simulated O'Hare. One slower is waited for.
	pushStartsWithin = 40 * time.Second
	// tugMps and taxiMps are three knots and fifteen: a tug pushing, and an aircraft
	// taxiing that is not reported faster.
	tugMps, taxiMps = 1.5, 7.7
	// pushWaitMeters is how far short of the end of a push the taxi behind it is
	// stopped: the 120 metres of spacing, and time to hear it.
	pushWaitMeters = 300.0
	// pushPassMeters is how near the end of a push a taxi goes on past it: told to
	// stop there, it could stop where the aircraft is being pushed to.
	pushPassMeters = 90.0
)

// facedAhead is the junction a push faces, entered from the end of the push and left
// by a way that is known. The entry is written as no taxi's is, so a taxi leaving the
// same way is one this zone merges with, and is named by the reservation.
func facedAhead(facility, flightID string, until time.Time, path []string, exit string) contract.SurfaceZone {
	zone := contract.Intersection(facility, flightID, pushedOnto+path[len(path)-2], path[len(path)-1], exit)
	zone.Purpose, zone.Until = "pushback", until
	return zone
}

// pushAheadOf takes the pavement of a push refused only by taxis it can go out in
// front of, and answers which they are. Refused, it holds nothing it did not hold.
func (m *Module) pushAheadOf(ctx context.Context, field *diagram, input contract.Input, plan pushPlan, conflicts []contract.SurfaceZone) ([]string, bool) {
	if len(plan.onward) < 3 || len(conflicts) == 0 {
		return nil, false
	}
	facility, flightID, until := input.Station.Facility, input.Flight.ID, input.Since().Add(routeAuthority)
	end, exit := plan.path[len(plan.path)-2], plan.onward[2]
	faced := facedAhead(facility, flightID, until, plan.path, exit)
	var behind []string
	for _, standing := range conflicts {
		if standing.Place != faced.Place || standing.Purpose != "taxi" || standing.Movement != end+">"+exit ||
			!m.roomToPush(field, input, plan, standing.FlightID) {
			return nil, false
		}
		if !slices.Contains(behind, standing.FlightID) {
			behind = append(behind, standing.FlightID)
		}
	}

	push := append(contract.ZonesAlong(facility, flightID, "pushback", until, plan.path), faced)
	push = append(push, pushStops(facility, flightID, until, plan.path)...)
	// Asked for and not kept: the marks, as for every push, and the way on.
	asked := append(marked(push, "pushback"), marksOf(givenBack, "pushback", push)...)
	asked = append(asked, marksOf(wanted, "pushback", push)...)
	asked = append(asked, contract.ZonesAlong(facility, flightID, "pushback", until, plan.onward)[2:]...)
	reservation, err := m.zones.Reserve(ctx, append(slices.Clone(push), asked...))
	if err != nil || !reservation.Granted {
		return nil, false
	}
	give := asked
	joined := slices.ContainsFunc(reservation.Merging, func(zone contract.SurfaceZone) bool {
		// Somebody given the junction since the question above.
		return zone.Place == faced.Place && !slices.Contains(behind, zone.FlightID)
	})
	if joined {
		give = append(give, push...)
	}
	places := make([]string, 0, len(give))
	for _, zone := range give {
		places = append(places, zone.Place)
	}
	_ = m.zones.Release(ctx, facility, flightID, places...)
	return behind, !joined
}

// roomToPush is a taxi far enough from the end of a push for the aircraft to be out
// on the taxiway, where the taxi behind can see it, before that one is near. One that
// is standing may go on at any moment, so it counts as taxiing.
func (m *Module) roomToPush(field *diagram, input contract.Input, plan pushPlan, flightID string) bool {
	track, seen := trackOf(input, flightID)
	at := track.Position()
	if !seen || !at.Usable() || !track.Fresh(input.Since(), trafficFreshness) {
		return false
	}
	pushed := 0.0
	for i := 0; i+2 < len(plan.path); i++ {
		from, to := field.nodes[plan.path[i]], field.nodes[plan.path[i+1]]
		here := from.Position()
		pushed += here.SurfaceMeters(to.Position())
	}
	seconds := pushStartsWithin.Seconds() + max(0, pushed-pavementMeters)/tugMps
	speed := max(taxiMps, track.GroundspeedKts*1852/3600)
	end := field.nodes[plan.path[len(plan.path)-2]]
	return at.SurfaceMeters(end.Position()) >= seconds*speed+spacingHoldMeters
}

// notPastAPush refuses a route that a reservation granted over the junction faced by
// a push let out in front of another taxi, and puts back what the flight held before.
// The shared authority lets the two merge, which is right for the taxis the push was
// let out in front of and for nobody who asks later.
func (m *Module) notPastAPush(ctx context.Context, input contract.Input, taken, before []contract.SurfaceZone, reservation contract.SurfaceReservation) contract.SurfaceReservation {
	var pushes []contract.SurfaceZone
	for _, zone := range reservation.Merging {
		if zone.Purpose == "pushback" && strings.HasPrefix(zone.Movement, pushedOnto) {
			pushes = append(pushes, zone)
		}
	}
	if len(pushes) == 0 {
		return reservation
	}
	var give []string
	for _, zone := range taken {
		if !slices.ContainsFunc(before, func(held contract.SurfaceZone) bool { return held.Place == zone.Place }) {
			give = append(give, zone.Place)
		}
	}
	if len(give) > 0 {
		_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, give...)
	}
	if len(before) > 0 {
		_, _ = m.zones.Reserve(ctx, before)
	}
	return contract.SurfaceReservation{Conflicts: pushes}
}

// pushInFront is an aircraft pushed, or about to be, out in front of this one.
type pushInFront struct {
	track  contract.Track
	meters float64
	// out is one already on this aircraft's route.
	out bool
}

// pushAhead is the push this aircraft has to wait behind: one let out onto its route
// ahead of it, that has no taxi yet.
func (m *Module) pushAhead(ctx context.Context, field *diagram, state State, input contract.Input) *pushInFront {
	own := input.World.Ownship.Position()
	if m.zones == nil || state.Taxi == nil || len(state.Taxi.Path) < 2 || !own.Usable() ||
		state.HandedToTower || state.AwayAtTower != "" || state.RampHeld != "" {
		return nil
	}
	path := state.Taxi.Path
	on, nearest := 0, -1.0
	places := make([]geo.Point, len(path))
	for i, id := range path {
		node := field.nodes[id]
		places[i] = node.Position()
		if i == 0 {
			continue
		}
		if meters := own.MetersFromSegment(places[i-1], places[i]); nearest < 0 || meters < nearest {
			on, nearest = i, meters
		}
	}
	var found *pushInFront
	for _, track := range input.World.Tracks {
		if track.FlightID == "" || track.FlightID == input.Flight.ID || !onSurfaceWith(track, input.World.Ownship) ||
			own.SurfaceMeters(track.Position()) > pushWaitMeters+pushMaxMeters+atStandMeters {
			continue
		}
		held, err := m.zones.Held(ctx, input.Station.Facility, track.FlightID)
		if err != nil {
			continue
		}
		for _, zone := range held {
			entry, _, _ := strings.Cut(zone.Movement, ">")
			end, ahead := strings.CutPrefix(entry, pushedOnto)
			faced, junction := zone.At()
			if zone.Purpose != "pushback" || !ahead || !junction || strings.HasPrefix(faced, pushedOnto) {
				continue
			}
			for i := on; i+1 < len(path); i++ {
				if path[i] != end || path[i+1] != faced {
					continue
				}
				meters := own.SurfaceMeters(places[i])
				if meters <= pushWaitMeters && (found == nil || meters < found.meters) {
					_, _, out := placeOnRoute(field, track, path)
					found = &pushInFront{track: track, meters: meters, out: out}
				}
				break
			}
		}
	}
	return found
}

// keepSpacing stops an aircraft short of a push let out in front of it, and otherwise
// behind whatever is ahead (watchSpacing). The hold ends as any hold for spacing does,
// once the pushed aircraft has its taxi and there is room behind it.
func keepSpacing(rec *recorder, field *diagram, state State, input contract.Input, push *pushInFront) (contract.Outcome, bool, error) {
	if push == nil {
		return watchSpacing(rec, field, state, input)
	}
	speed := input.World.Ownship.GroundspeedKts
	if state.SpacingHeld != "" {
		notClear(rec, state, input, push.track, push.meters, false)
		if !holdUnheard(state, input) {
			return contract.Outcome{}, false, nil
		}
	}
	if speed <= spacingMovingKts {
		return contract.Outcome{}, false, nil
	}
	if push.meters < pushPassMeters {
		return watchSpacing(rec, field, state, input)
	}
	outcome, err := sayHold(rec, input, push.track, push.meters, false)
	if err == nil && outcome.Transmission != nil {
		// Heard any later, it could stop the aircraft where the push ends.
		seconds := (push.meters - pushPassMeters) / (speed * 1852 / 3600)
		outcome.Transmission.StaleAt = input.Since().Add(max(time.Second, time.Duration(seconds*float64(time.Second))))
	}
	return outcome, true, err
}
