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

// Ground's own limits on shared surface authority. They are controller
// judgements about aircraft on a surface, so they live here rather than in
// configuration.
const (
	// routeAuthority is how long a taxi route's pavement is held before it
	// lapses on its own. It is crash recovery only: pavement is released when
	// the aircraft is seen past it, and a route still in use is renewed, so
	// this bounds what a console killed mid-instruction can keep.
	routeAuthority = 15 * time.Minute
	// trafficFreshness is how old a surface target may be before Ground stops
	// believing its position. An aircraft taxiing at fifteen knots covers a
	// hundred and fifty metres in twenty seconds, so an older target is
	// evidence neither of a clear taxiway nor of a blocked one.
	trafficFreshness = 20 * time.Second
	// pavementMeters is how close to a segment or a point a target has to be to
	// count as on it. A taxiway is some twenty-five metres wide and traffic
	// feed positions are imprecise, so this is deliberately wider than the
	// pavement.
	pavementMeters = 30
	// surfaceCeilingFt is how far above the aircraft Ground still treats a
	// target as being on the same surface, for a return that does not say
	// whether it has weight on its wheels.
	surfaceCeilingFt = 100
)

// reserveRoute takes the pavement a planned route needs, all of it or none. The
// second result reports whether shared authority was asked at all.
//
// The lock is directional: aircraft going one way down a taxiway queue on it,
// and two sent at each other are refused. The whole route has to be free, and
// what is after `to`, the line it is held short of a runway at, is then given
// back and only marked (onward.go).
//
// Without the port Ground still taxis aircraft. A single console sees every
// route it has issued; what it cannot do is coordinate with a second one.
func (m *Module) reserveRoute(ctx context.Context, input contract.Input, path []string, to string) (contract.SurfaceReservation, bool) {
	return m.reserve(ctx, input, path, to, false, nil)
}

// reserveNewRoute is reserveRoute for a route this flight does not have yet. It is
// refused too for pavement an aircraft waiting to cross has asked for again
// (way_back.go), unless this one was pushed out, by the path given, into its way.
func (m *Module) reserveNewRoute(ctx context.Context, input contract.Input, path []string, to string, pushed []string) (contract.SurfaceReservation, bool) {
	return m.reserve(ctx, input, path, to, true, pushed)
}

func (m *Module) reserve(ctx context.Context, input contract.Input, path []string, to string, fresh bool, pushed []string) (contract.SurfaceReservation, bool) {
	if m.zones == nil || len(path) < 2 {
		return contract.SurfaceReservation{Granted: true}, false
	}
	zones := contract.ZonesAlong(
		input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path)
	_, after := piece(zones, path, to)
	taking := append(slices.Clone(zones), marked(after, "taxi")...)
	var asked []string
	if fresh {
		marks := marksOf(wanted, "", zones)
		taking, asked = append(taking, marks...), namesOf(marks)
	}
	before, err := m.zones.Held(ctx, input.Station.Facility, input.Flight.ID)
	if err != nil {
		return contract.SurfaceReservation{}, true
	}
	reservation, err := m.zones.Reserve(ctx, taking)
	if err == nil && !reservation.Granted && m.inTheWay(ctx, input, pushed, reservation.Conflicts) {
		taking, asked = taking[:len(taking)-len(asked)], nil
		reservation, err = m.zones.Reserve(ctx, taking)
	}
	if err != nil {
		// Another console may already have given this pavement away, so an
		// unreachable authority refuses the route.
		return contract.SurfaceReservation{}, true
	}
	reservation = m.notPastAPush(ctx, input, taking, before, reservation)
	if reservation.Granted && len(after)+len(asked) > 0 {
		places := slices.Clone(asked)
		for _, zone := range after {
			places = append(places, zone.Place)
		}
		// One that fails leaves the whole route held, which is only slower.
		_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, places...)
	}
	return reservation, true
}

// releaseRoute gives back every piece of pavement this flight holds, so the
// caller need not know what the old route was.
func (m *Module) releaseRoute(ctx context.Context, input contract.Input) {
	if m.zones == nil {
		return
	}
	// A failed release leaves the pavement held until it lapses. That is never
	// a reason to fail the turn.
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID)
}

// releasePassed gives back the pavement behind the aircraft on its own route.
// Release follows observed progress rather than a predicted time, because
// Ground cannot know how long a taxi takes and a timer could give away pavement
// still in use.
func (m *Module) releasePassed(ctx context.Context, input contract.Input, field *diagram, path []string) {
	if m.zones == nil || field == nil || len(path) < 2 {
		return
	}
	// Only at a place, never between two. An aircraft that took a wrong turn may
	// cross a later part of its route on the way back to this one.
	here, ok := placeReached(field, input.World.Ownship, path)
	if !ok || here < 2 {
		return
	}
	// An aircraft more than halfway down a segment is nearest the place at its
	// far end and still on the segment, so only what lies before the place
	// preceding the nearest one is behind it.
	behind := contract.ZonesAlong(
		input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path[:here])
	places := placesOf(behind)
	if len(places) == 0 {
		return
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, places...)
}

// releaseSuperseded gives back the pavement an old route held and a new one
// does not need. It runs after the new route has been granted, because an
// aircraft whose amendment is refused is still on the old route and must keep
// its authority.
func (m *Module) releaseSuperseded(ctx context.Context, input contract.Input, previous, current []string) {
	if m.zones == nil || len(previous) < 2 {
		return
	}
	until := input.Since().Add(routeAuthority)
	facility, flightID := input.Station.Facility, input.Flight.ID

	keeping := make(map[string]bool)
	for _, zone := range contract.ZonesAlong(facility, flightID, "taxi", until, current) {
		keeping[zone.Place] = true
	}
	var giving []contract.SurfaceZone
	for _, zone := range contract.ZonesAlong(facility, flightID, "taxi", until, previous) {
		if !keeping[zone.Place] {
			giving = append(giving, zone)
		}
	}
	if len(giving) == 0 {
		return
	}
	_ = m.zones.Release(ctx, facility, flightID, placesOf(giving)...)
}

// routeRenewal is how long a route's pavement goes before Ground takes it
// again. A third of its authority, so a report or two missed never lets it
// lapse.
const routeRenewal = routeAuthority / 3

// renewRoute keeps a route's pavement held while its aircraft is still on it,
// so a taxi that outlasts routeAuthority does not lose the pavement to an
// aircraft coming the other way.
//
// It reserves again what is ahead of the aircraft (pathAhead). Where that is
// refused, because somebody was given a piece of it after it lapsed, what the
// flight still holds is extended on its own, and a head-on is left to
// breakHeadOn. So it is where the aircraft is off its route: taking the route
// again would take what it has already passed. One that holds nothing any more
// takes all of it, because the way ahead has to be its own.
func (m *Module) renewRoute(ctx context.Context, rec *recorder, input contract.Input, field *diagram, instruction TaxiInstruction) {
	if m.zones == nil || field == nil || len(instruction.Path) < 2 {
		return
	}
	over := wentOver(field, input, instruction)
	if instruction.GivenBack && !over {
		if input.Since().Sub(instruction.Reserved) >= routeRenewal {
			m.renewHeld(ctx, rec, input)
		}
		return
	}
	if !over && !instruction.Reserved.IsZero() && input.Since().Sub(instruction.Reserved) < routeRenewal {
		return
	}
	facility, flightID := input.Station.Facility, input.Flight.ID
	until := input.Since().Add(routeAuthority)
	remaining, known := pathAhead(field, input, instruction.Path)
	if over {
		// Across the runway without having been offered to Tower. It is on the
		// rest of its route, so that is taken as soon as it is free.
		next := lineAfter(field, instruction, instruction.ReservedTo)
		if reservation, _ := m.reserveRoute(ctx, input, remaining, next); reservation.Granted {
			rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since(), ReservedTo: &next})
			return
		}
		if !instruction.Reserved.IsZero() && input.Since().Sub(instruction.Reserved) < routeRenewal {
			return
		}
	}
	held, err := m.heldForTaxi(ctx, input)
	if err != nil {
		return
	}
	if !over && (known || len(held) == 0) && len(remaining) >= 2 {
		zones, after := piece(contract.ZonesAlong(facility, flightID, "taxi", until, remaining), remaining, instruction.ReservedTo)
		marks := append(marked(after, "taxi"), givesWayMark(input, field, instruction, remaining)...)
		reservation, err := m.zones.Reserve(ctx, append(slices.Clone(zones), marks...))
		if err == nil && reservation.Granted {
			rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since()})
			return
		}
	}
	m.extend(ctx, rec, input, held)
}

// renewHeld extends the taxi pavement a flight holds and takes nothing more.
func (m *Module) renewHeld(ctx context.Context, rec *recorder, input contract.Input) {
	held, err := m.heldForTaxi(ctx, input)
	if err != nil {
		return
	}
	m.extend(ctx, rec, input, held)
}

// extend holds pavement a flight already has for another routeAuthority.
func (m *Module) extend(ctx context.Context, rec *recorder, input contract.Input, held []contract.SurfaceZone) {
	for i := range held {
		held[i].Until = input.Since().Add(routeAuthority)
	}
	if len(held) > 0 {
		if reservation, err := m.zones.Reserve(ctx, held); err != nil || !reservation.Granted {
			return
		}
	}
	rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since()})
}

// heldForTaxi is the pavement this flight holds for its taxi route.
func (m *Module) heldForTaxi(ctx context.Context, input contract.Input) ([]contract.SurfaceZone, error) {
	held, err := m.zones.Held(ctx, input.Station.Facility, input.Flight.ID)
	if err != nil {
		return nil, err
	}
	taxi := make([]contract.SurfaceZone, 0, len(held))
	for _, zone := range held {
		if zone.Purpose == "taxi" {
			taxi = append(taxi, zone)
		}
	}
	return taxi, nil
}

// renewPushback keeps the pavement a push holds while the aircraft stands on it
// waiting for its taxi, however long that is. Left to lapse, another aircraft
// was sent up behind one still held there, and each then kept the other from
// going.
func (m *Module) renewPushback(ctx context.Context, state State, input contract.Input) {
	if m.zones == nil || state.Pushback == nil || !state.Pushback.Approved || !input.World.Ownship.OnGround {
		return
	}
	held, err := m.zones.Held(ctx, input.Station.Facility, input.Flight.ID)
	if err != nil {
		return
	}
	until := input.Since().Add(routeAuthority)
	var renewing []contract.SurfaceZone
	for _, zone := range held {
		if zone.Purpose == "pushback" && until.Sub(zone.Until) >= routeRenewal {
			zone.Until = until
			renewing = append(renewing, zone)
		}
	}
	if len(renewing) > 0 {
		// Its own pavement, extended. Failing, it is tried again on the next report.
		_, _ = m.zones.Reserve(ctx, renewing)
	}
}

// progressAlong is how far down its own route the aircraft has got, as the
// index of the place it is at, or of the last one it passed where it is on the
// segment between two: places can be hundreds of metres apart. It reports false
// for an aircraft off its route, and for one beside two separate parts of it,
// where it could be on either.
func progressAlong(field *diagram, position contract.AircraftState, path []string) (int, bool) {
	if here, ok := placeReached(field, position, path); ok {
		return here, true
	}
	at := position.Position()
	if !at.Usable() {
		return 0, false
	}
	first, last := -1, -1
	for i := 0; i+1 < len(path); i++ {
		from, fromKnown := field.nodes[path[i]]
		to, toKnown := field.nodes[path[i+1]]
		if !fromKnown || !toKnown || at.MetersFromSegment(from.Position(), to.Position()) > pavementMeters {
			continue
		}
		switch {
		case first < 0:
			first = i
		case i != last+1:
			return 0, false
		}
		last = i
	}
	return max(first, 0), first >= 0
}

// placeReached is the index of the place on its own route the aircraft is
// nearest to. It reports false when the aircraft is not within pavementMeters of
// any.
func placeReached(field *diagram, position contract.AircraftState, path []string) (int, bool) {
	at := position.Position()
	if !at.Usable() {
		return 0, false
	}
	best, bestMeters, found := 0, math.MaxFloat64, false
	for i, id := range path {
		node, ok := field.nodes[id]
		if !ok {
			continue
		}
		meters := at.SurfaceMeters(node.Position())
		if meters < bestMeters {
			best, bestMeters, found = i, meters, true
		}
	}
	if !found || bestMeters > pavementMeters {
		return 0, false
	}
	return best, true
}

// blocker is one target on a planned route that Ground cannot account for.
type blocker struct {
	track contract.Track
	// where is the place it is on, as a controller would say it.
	where string
	// why is what is wrong with it: unidentified, or too old to believe.
	why string
}

// What Ground does about somebody already on a route it is about to issue.
const (
	// trafficClear is nobody on the route worth saying anything about.
	trafficClear = iota
	// trafficHold is a target this position cannot account for, or one coming
	// the other way. The aircraft stops.
	trafficHold
	// trafficFollow is an aircraft ahead going the same way. FAA 3-7-1 issues
	// a taxi instruction with FOLLOW rather than stopping everybody behind it.
	trafficFollow
)

// taxiTrafficMeters is how near traffic on the route has to be to stop a taxi
// being issued. Farther than this the aircraft is sent, and watchSpacing stops
// it short of the traffic if it closes. Two aircraft closing at taxi speed take
// most of a minute to cover 800 metres.
const taxiTrafficMeters = 800.0

// opposingKts is how fast a target has to be taxiing before the direction it
// reports counts as coming the other way. Surveillance calls a target moving
// from one knot, where its reported track is mostly position noise. Slower than
// this, it is traffic ahead to taxi up behind.
const opposingKts = 3.0

// blockingTraffic reads the traffic already on a route Ground is about to
// issue, and says whether to go, hold or follow.
//
// A target that is unidentified, stale or not an aircraft holds the taxi,
// because it cannot be ruled out as an obstruction. So does an identified
// aircraft coming the other way on the same pavement. One going the same way is
// a leader to follow. Direction is only asked of a moving target, because
// GroundTrackDeg means nothing otherwise.
//
// A stopped aircraft is a leader only if it is going where this one is going;
// otherwise the follower stops behind an aircraft that may never move. Ground
// cannot read another flight's instructions, but it can read the pavement each
// flight holds: a flight with no taxi route is not taxiing anywhere, and one
// holding this route's pavement the other way is nose to nose with this one.
// With a nil taxiing there is nothing to ask, and every stopped aircraft is a
// leader.
//
// A stopped aircraft behind this one is not in its way (behindOnRoute). Of two that
// stand one behind the other, each held for the other, the one in front goes. Without
// taxiing, as for a pushback, there is no behind.
//
// An aircraft parked on a stand beside the route is ignored, except on the
// stand the route leads to or from. One in the queue at the runway the route
// ends at is always a leader.
func blockingTraffic(field *diagram, input contract.Input, path []string, at time.Time, taxiing taxiAuthority) (blocker, int) {
	if field == nil || len(path) < 2 {
		return blocker{}, trafficClear
	}
	ownship := input.World.Ownship
	var leader blocker
	leaderMeters, led := 0.0, false
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || !onSurfaceWith(track, ownship) {
			continue
		}
		// Distant traffic is no reason to keep the aircraft where it is.
		// watchSpacing stops an aircraft that closes on anything ahead, so the
		// clearance only answers for what is near enough to meet before then.
		ownshipPosition := ownship.Position()
		if ownshipPosition.Usable() &&
			ownshipPosition.SurfaceMeters(track.Position()) > taxiTrafficMeters {
			continue
		}
		where, heading, on := placeOnRoute(field, track, path)
		if !on {
			continue
		}
		stopped := track.Motion != contract.MotionMoving
		if stopped && parkedBeside(field, track, path) {
			continue
		}
		switch {
		case !track.Identified():
			return blocker{track: track, where: where, why: "unidentified"}, trafficHold
		case !track.Fresh(at, trafficFreshness):
			return blocker{track: track, where: where, why: "stale"}, trafficHold
		case track.Actor != contract.ActorAircraft:
			// A pilot cannot be told to follow something this console can only
			// describe as a target.
			return blocker{track: track, where: where, why: "not_an_aircraft"}, trafficHold
		case track.Motion == contract.MotionMoving && track.GroundspeedKts >= opposingKts &&
			opposed(track.GroundTrackDeg, heading):
			return blocker{track: track, where: where, why: "opposing"}, trafficHold
		case stopped && taxiing != nil && behindOnRoute(field, ownship, track, path):
			// A route starts at the nearest charted place, which can be behind the
			// aircraft, with somebody standing there.
			continue
		case stopped && !queuedAtEnd(field, track, path) && taxiing.notGoingThisWay(track.FlightID, path):
			return blocker{track: track, where: where, why: "holding"}, trafficHold
		}
		// A leader, and the one to follow is the nearest: the picture lists
		// tracks in no order a pilot could look for.
		meters := 0.0
		if ownshipPosition.Usable() {
			meters = ownshipPosition.SurfaceMeters(track.Position())
		}
		if !led || meters < leaderMeters {
			leader, leaderMeters, led = blocker{track: track, where: where, why: "leading"}, meters, true
		}
	}
	if led {
		return leader, trafficFollow
	}
	return blocker{}, trafficClear
}

// taxiAuthority reads the pavement another flight holds at this field, from
// the shared movement authority. Nil asks nothing.
type taxiAuthority func(flightID string) (held []contract.SurfaceZone, known bool)

// notGoingThisWay is a flight this authority can answer for whose taxi route
// does not run with this path: it holds none, or holds some of the same
// pavement the other way. A flight it cannot name, or a question it could not
// answer, is not evidence either way.
func (taxiing taxiAuthority) notGoingThisWay(flightID string, path []string) bool {
	if taxiing == nil || flightID == "" {
		return false
	}
	held, known := taxiing(flightID)
	if !known {
		return false
	}
	return !runsWith(held, path)
}

// runsWith reports a taxi route holding some of a path's pavement the same
// way the path goes over it.
func runsWith(held []contract.SurfaceZone, path []string) bool {
	mine := map[string]string{}
	for _, zone := range contract.ZonesAlong("", "", "", time.Time{}, path) {
		mine[zone.Place] = zone.Movement
	}
	for _, zone := range held {
		if zone.Purpose != "taxi" {
			continue
		}
		if movement, shared := mine[zone.Place]; shared && movement == zone.Movement {
			return true
		}
	}
	return false
}

// taxiing is the taxiAuthority for the field this input is at.
func (m *Module) taxiing(ctx context.Context, input contract.Input) taxiAuthority {
	if m.zones == nil {
		return nil
	}
	facility := input.Station.Facility
	return func(flightID string) ([]contract.SurfaceZone, bool) {
		held, err := m.zones.Held(ctx, facility, flightID)
		if err != nil {
			return nil, false
		}
		return held, true
	}
}

// parkedBeside reports a stopped aircraft on a stand the route does not lead
// to or from.
func parkedBeside(field *diagram, track contract.Track, path []string) bool {
	stand, parked := field.standAt(contract.AircraftState{
		LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg, OnGround: true,
	})
	if !parked {
		return false
	}
	return !slices.Contains(path, stand.ID)
}

// onOtherStand reports an aircraft parked on a stand the route does not lead to or from, and
// not one that has left it and stands near. A track that stands still has no heading to
// find its nose gear by, so it may be as far from the stand's point as its nose gear is
// from it.
func onOtherStand(field *diagram, track contract.Track, path []string) bool {
	if track.Motion != contract.MotionStopped || !parkedBeside(field, track, path) {
		return false
	}
	at := track.Position()
	return slices.ContainsFunc(field.surface.Nodes, func(node contract.SurfaceNode) bool {
		return node.Kind == contract.SurfaceParking &&
			at.SurfaceMeters(node.Position()) <= onStandMeters+field.noseGearMeters(track.AircraftType)
	})
}

// queuedAtEnd reports a stopped aircraft in the queue at the runway the route
// ends at. The queue is Tower's to release, and its aircraft have long since
// given back the taxi route they came by: waiting behind them is following
// them.
func queuedAtEnd(field *diagram, track contract.Track, path []string) bool {
	end, known := field.nodes[path[len(path)-1]]
	if !known || end.Kind == contract.SurfaceParking {
		return false
	}
	endPosition := end.Position()
	return endPosition.SurfaceMeters(track.Position()) <= atRunwayMeters
}

// opposed reports two things travelling along one piece of pavement in opposite
// directions. Anything within ninety degrees of the way the route runs is going
// the same way: the limit is generous because taxiways bend and reported tracks
// wander.
func opposed(trackDeg, routeDeg float64) bool {
	difference := math.Mod(math.Abs(trackDeg-routeDeg), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference > 90
}

// onSurfaceWith reports whether a target is on the same surface as the aircraft
// being taxied. Where the return does not say it has weight on its wheels, a
// target near this aircraft's own altitude counts as on the ground.
func onSurfaceWith(track contract.Track, ownship contract.AircraftState) bool {
	if track.OnGround {
		return true
	}
	if !ownship.OnGround {
		return false
	}
	return math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL) <= surfaceCeilingFt
}

// placeOnRoute is where on a planned route a target is standing, named the way
// a controller would say it, and the true direction the route runs there.
func placeOnRoute(field *diagram, track contract.Track, path []string) (string, float64, bool) {
	for i := 0; i+1 < len(path); i++ {
		from, fromKnown := field.nodes[path[i]]
		to, toKnown := field.nodes[path[i+1]]
		if !fromKnown || !toKnown {
			continue
		}
		if metersToSegment(track.LatitudeDeg, track.LongitudeDeg, from, to) > pavementMeters {
			continue
		}
		heading := bearingBetween(from, to)
		if taxiway, named := field.taxiwayBetween(from.ID, to.ID); named {
			return taxiway, heading, true
		}
		return placeName(field, to), heading, true
	}
	return "", 0, false
}

// bearingBetween is the direction one place lies from another, true.
func bearingBetween(from, to contract.SurfaceNode) float64 {
	scale := math.Cos(from.LatitudeDeg * math.Pi / 180)
	east := (to.LongitudeDeg - from.LongitudeDeg) * scale
	north := to.LatitudeDeg - from.LatitudeDeg
	degrees := math.Atan2(east, north) * 180 / math.Pi
	if degrees < 0 {
		degrees += 360
	}
	return degrees
}

// placeName is what a pilot would call a place on the field, or "". It never
// returns the node's identifier, which means nothing on the radio. An unnamed
// place is called by the taxiway it lies on when every segment through it is
// that one taxiway.
func placeName(field *diagram, node contract.SurfaceNode) string {
	if node.Name != "" {
		return node.Name
	}
	if node.Runway != "" {
		return node.Runway
	}
	if field == nil {
		return ""
	}
	taxiway := ""
	for _, edge := range field.out[node.ID] {
		switch {
		case edge.Taxiway == "":
			return ""
		case taxiway == "":
			taxiway = edge.Taxiway
		case taxiway != edge.Taxiway:
			// A junction: on two taxiways at once, and on neither by name.
			return ""
		}
	}
	return taxiway
}

// metersToSegment is how far a position is from the stretch of pavement between
// two places, rather than from either end of it. An aircraft stopped in the
// middle of a segment is on it, and is no distance at all from either node.
func metersToSegment(latitudeDeg, longitudeDeg float64, from, to contract.SurfaceNode) float64 {
	// Flat-earth projection: over a taxiway segment of a few hundred metres the
	// error is centimetres, and it avoids a great-circle solve per track per
	// segment.
	scale := math.Cos(from.LatitudeDeg * math.Pi / 180)
	ax, ay := 0.0, 0.0
	bx := (to.LongitudeDeg - from.LongitudeDeg) * scale
	by := to.LatitudeDeg - from.LatitudeDeg
	px := (longitudeDeg - from.LongitudeDeg) * scale
	py := latitudeDeg - from.LatitudeDeg

	length := bx*bx + by*by
	if length == 0 {
		point := geo.At(latitudeDeg, longitudeDeg)
		return point.SurfaceMeters(from.Position())
	}
	// How far along the segment the nearest point is, clamped so that a target
	// beyond one end is measured from that end.
	along := ((px-ax)*bx + (py-ay)*by) / length
	along = math.Min(1, math.Max(0, along))

	nearestLon := from.LongitudeDeg + along*(to.LongitudeDeg-from.LongitudeDeg)
	nearestLat := from.LatitudeDeg + along*(to.LatitudeDeg-from.LatitudeDeg)
	point := geo.At(latitudeDeg, longitudeDeg)
	return point.SurfaceMeters(geo.At(nearestLat, nearestLon))
}

// trackOf is the picture's track for another flight, if the picture has it.
func trackOf(input contract.Input, flightID string) (contract.Track, bool) {
	for _, track := range input.World.Tracks {
		if track.FlightID == flightID && flightID != "" {
			return track, true
		}
	}
	return contract.Track{}, false
}

// conflictsPlace names the first of a refusal's conflicts that can be named.
// The first conflict is often a junction, which belongs to no one taxiway; one
// further down the list may be on one, and "traffic on Romeo" tells a pilot
// where to look where "traffic" alone does not.
func conflictsPlace(field *diagram, conflicts []contract.SurfaceZone) string {
	for _, zone := range conflicts {
		if where := conflictPlace(field, zone); where != "" {
			return where
		}
	}
	return ""
}

// conflictPlace is what a refused reservation was refused by, named the way a
// controller would say it. A conflict carries node identifiers, because that is
// what pavement is keyed by.
//
// An intersection joining two taxiways is on neither by name, so it is named by
// the taxiway the other aircraft is coming along, which is where the pilot
// should look, and failing that by the one it is leaving on.
func conflictPlace(field *diagram, zone contract.SurfaceZone) string {
	if field == nil {
		return ""
	}
	zone.Place = unmarked(zone.Place)
	if from, to, isSegment := zone.Between(); isSegment {
		if taxiway, named := field.taxiwayBetween(from, to); named {
			return taxiway
		}
		if taxiway, named := field.taxiwayBetween(to, from); named {
			return taxiway
		}
	}
	if node, isPoint := zone.At(); isPoint {
		node = strings.TrimPrefix(node, pushedOnto)
		if place, known := field.nodes[node]; known {
			if name := placeName(field, place); name != "" {
				return name
			}
		}
		if in, out, found := strings.Cut(zone.Movement, ">"); found {
			for _, leg := range [][2]string{{in, node}, {node, out}} {
				if taxiway, _ := field.taxiwayBetween(leg[0], leg[1]); taxiway != "" {
					return taxiway
				}
				if taxiway, _ := field.taxiwayBetween(leg[1], leg[0]); taxiway != "" {
					return taxiway
				}
			}
		}
	}
	return ""
}
