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

// Ground's own limits on shared surface authority. Every one is a controller
// judgement about aircraft on a surface, so they live here rather than in
// configuration somebody could tune from outside the role.
const (
	// routeAuthority is how long a taxi route's pavement is held before it
	// lapses on its own.
	//
	// It is crash recovery and nothing else. Pavement goes back when the
	// aircraft is seen past it, because Ground cannot know how long a taxi
	// takes; this only bounds what a console killed mid-instruction can keep.
	// Generous on purpose: a taxi that outlives it is one whose controller has
	// been dead for a quarter of an hour.
	routeAuthority = 15 * time.Minute
	// trafficFreshness is how old a surface target may be before Ground stops
	// believing it is still where the picture says.
	//
	// An aeroplane taxiing at fifteen knots covers a hundred and fifty metres
	// in twenty seconds, which is most of the way down a segment. A target
	// older than that is not evidence of a clear taxiway or of a blocked one.
	trafficFreshness = 20 * time.Second
	// pavementMeters is how close to a segment or a point a target has to be
	// to count as on it. A taxiway is some twenty-five metres wide and the
	// positions here are somebody else's traffic feed, so this is deliberately
	// wider than the concrete.
	pavementMeters = 30
	// surfaceCeilingFt is how far above the aircraft Ground still treats a
	// target as being on the same surface, for a return that does not say
	// whether it has weight on its wheels.
	surfaceCeilingFt = 100
)

// reserveRoute takes the pavement a planned route needs, all of it or none.
//
// The route the pilot is read and the authority behind it are different
// objects. The route is the instruction — the ordered taxiways that were
// spoken and that a later controller reads back. This is the lock, and it is
// directional, so a line of aircraft going one way down a taxiway is a queue
// and two sent at each other is refused.
//
// Without the port Ground still taxis aircraft. A console assembled with no
// shared authority is one console, and one console's Ground already sees every
// route it has issued; what it cannot do is coordinate with a second one. The
// alternative — refusing to move anybody — would make the port mandatory by
// stealth.
func (m *Module) reserveRoute(ctx context.Context, input contract.Input, path []string) (contract.SurfaceReservation, bool) {
	if m.zones == nil || len(path) < 2 {
		return contract.SurfaceReservation{Granted: true}, false
	}
	zones := contract.ZonesAlong(
		input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path)
	reservation, err := m.zones.Reserve(ctx, zones)
	if err != nil {
		// Shared authority this console cannot reach is not permission to
		// issue movement authority anyway: the whole reason it exists is that
		// another console may have given this pavement away already.
		return contract.SurfaceReservation{}, true
	}
	return reservation, true
}

// releaseRoute gives back every piece of pavement this flight holds.
//
// A cancelled taxi, an instruction the aircraft never heard, a route replaced
// by a new one and a flight session that ended all need the same thing, and
// none of them can be trusted to remember what the old route was.
func (m *Module) releaseRoute(ctx context.Context, input contract.Input) {
	if m.zones == nil {
		return
	}
	// A failure here is a taxiway that stays held until it lapses, which is
	// what the expiry is for. It is never a reason to fail the turn: the pilot
	// has already been answered.
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID)
}

// releasePassed gives back the pavement the aircraft is demonstrably past.
//
// Release follows observed progress rather than a predicted time, because
// Ground cannot know how long a taxi takes and pavement handed on a timer
// would go to somebody else underneath a still-moving aeroplane. What is given
// back is only what is behind the aircraft on its own route: everything before
// the place it is nearest to now.
func (m *Module) releasePassed(ctx context.Context, input contract.Input, field *diagram, path []string) {
	if m.zones == nil || field == nil || len(path) < 2 {
		return
	}
	here, ok := progressAlong(field, input.World.Ownship, path)
	if !ok || here < 2 {
		return
	}
	// Nearest to a place is not past it. An aircraft more than halfway down
	// a segment is nearest the place at its far end and still on the
	// segment, and giving that back gave the concrete under it to anybody
	// asking for the other direction. What is behind is everything up to the
	// place before the nearest one.
	behind := contract.ZonesAlong(
		input.Station.Facility, input.Flight.ID, "taxi",
		input.Since().Add(routeAuthority), path[:here])
	places := make([]string, 0, len(behind))
	for _, zone := range behind {
		places = append(places, zone.Place)
	}
	if len(places) == 0 {
		return
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, places...)
}

// releaseSuperseded gives back the pavement an old route held and a new one
// does not need.
//
// It runs after the new route has been granted rather than before it is asked
// for. A refused amendment must not cost an aircraft the authority it already
// had: it is still on that concrete, and the answer to "the new way is blocked"
// is that it keeps the old one, not that it holds nothing.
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
	var giving []string
	for _, zone := range contract.ZonesAlong(facility, flightID, "taxi", until, previous) {
		if !keeping[zone.Place] {
			giving = append(giving, zone.Place)
		}
	}
	if len(giving) == 0 {
		return
	}
	_ = m.zones.Release(ctx, facility, flightID, giving...)
}

// routeRenewal is how long a route's pavement goes before Ground takes it
// again. A third of its authority, so a report or two missed never lets it
// lapse.
const routeRenewal = routeAuthority / 3

// renewRoute keeps a route's pavement held while its aircraft is still on it.
//
// The expiry on a zone is crash recovery: it gives back pavement a dead
// console can no longer release. It was also giving back pavement a live one
// had not finished with. Into Toronto on 2 December aircraft held on the
// ramp for twenty minutes outlived their routes' fifteen, and the lane they
// stood in was free to be given to an aircraft taxiing the other way; nothing
// reserved for longer than a quarter of an hour was safe from a head-on.
//
// What is ahead of the aircraft is taken again, from the place before the
// one it is nearest, as the instruction took it. Where that is refused,
// because somebody was given a piece of it while it lapsed, what the flight
// still holds is extended on its own, and the head-on is left to the watch
// that sees two aircraft standing nose to nose (breakHeadOn).
func (m *Module) renewRoute(ctx context.Context, rec *recorder, input contract.Input, field *diagram, instruction TaxiInstruction) {
	if m.zones == nil || field == nil || len(instruction.Path) < 2 {
		return
	}
	if !instruction.Reserved.IsZero() && input.Since().Sub(instruction.Reserved) < routeRenewal {
		return
	}
	facility, flightID := input.Station.Facility, input.Flight.ID
	until := input.Since().Add(routeAuthority)
	remaining := instruction.Path
	if here, ok := progressAlong(field, input.World.Ownship, instruction.Path); ok && here >= 1 {
		remaining = instruction.Path[here-1:]
	}
	if len(remaining) >= 2 {
		reservation, err := m.zones.Reserve(ctx, contract.ZonesAlong(facility, flightID, "taxi", until, remaining))
		if err == nil && reservation.Granted {
			rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since()})
			return
		}
	}
	held, err := m.zones.Held(ctx, facility, flightID)
	if err != nil {
		return
	}
	var renewing []contract.SurfaceZone
	for _, zone := range held {
		if zone.Purpose == "taxi" {
			zone.Until = until
			renewing = append(renewing, zone)
		}
	}
	if len(renewing) > 0 {
		if reservation, err := m.zones.Reserve(ctx, renewing); err != nil || !reservation.Granted {
			return
		}
	}
	rec.Add(eventTaxiRouteRenewed, taxiRouteRenewed{At: input.Since()})
}

// progressAlong is how far down its own route the aircraft has got, as the
// index of the place it is nearest to.
//
// It never runs backwards past what the aircraft is nearest to, and it wants
// the aircraft to actually be near a place before it believes anything: an
// aeroplane halfway between two points is still on the segment joining them,
// and giving that segment away would be giving away the concrete it is on.
func progressAlong(field *diagram, position contract.AircraftState, path []string) (int, bool) {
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
//
// Three answers, because there are three situations and they are not the same
// instruction. The console used to have two, and the missing one was the
// ordinary case: an identified aircraft taxiing the same way as the aircraft
// being routed is a queue, and a queue is what an airport is most of the time.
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
// being issued at all. Farther than this the aircraft is sent, and stopped
// short of the traffic if it ever closes on it. TS106, the A321 AC21 was held
// for at Montreal, was 1,080 metres away taxiing at seven knots: two aircraft
// closing at taxi speed take most of a minute to cover 800.
const taxiTrafficMeters = 800.0

// opposingKts is how fast a target has to be taxiing before the direction it
// reports says it is coming the other way. Surveillance calls a target moving
// from one knot, deliberately, so a creep toward a hold line still counts; but
// at one knot a reported track is mostly the position wandering, and the
// question here is whether two aeroplanes are about to meet nose to nose. At
// Hanoi KJ512 was on V at 1.2 knots, "tracking" 108, and AC21 was told to
// hold at its stand 360 metres away with nothing coming at it (G66). Slower
// than this, a target is traffic ahead to taxi up behind, which is what it is.
const opposingKts = 3.0

// blockingTraffic reads the traffic already on a route Ground is about to
// issue, and says which of the three answers it is.
//
// What has no safe answer is a target this console cannot name — it may be a
// vehicle, it may be stopped, it may be anything — and one old enough to have
// taxied somewhere else since. "Something is there and I cannot say what" does
// not read as "nothing is there", and both hold.
//
// An identified aircraft seen a moment ago is different, and it splits on which
// way it is pointing. Going the same way, it is a leader and the aircraft
// follows it; refusing that would stop a busy field working. Coming the other
// way on the same pavement, it is two aeroplanes nose to nose, which is the
// first thing in G2's list and produced nothing at all until now.
//
// Direction is only asked of a target that is moving, because GroundTrackDeg
// means nothing otherwise — a stopped aeroplane ahead is one to taxi up behind,
// whatever heading its last report carried.
//
// A stopped aircraft is a leader only if it is going where this one is going.
// Into Toronto on 2 December ACA1039 was told "follow the B38M" for UAL2603,
// which Ground itself had told to hold position half an hour before, and
// ACA105 "follow the A321" for ROU1642, held the same way: the followers
// stopped behind aircraft that were never going to move, and so did everything
// behind them. Ground cannot read another flight's instructions, but it can
// read the pavement each flight holds: an aircraft holding no taxi route is
// not taxiing anywhere, and one holding this route's pavement the other way is
// nose to nose with this one, as ACA763 and JZA780 were in the lane to Gate
// A3. Only one holding some of it the same way is a queue. Nil, with no shared
// authority, asks nothing, and every stopped aircraft is a leader as before.
//
// An aircraft parked on a stand beside the route is not on it at all: a
// taxilane runs along a row of gates, and a nose within a wingspan of the
// lane is not traffic to follow or to hold for. The stand the route leads
// to is the exception, because an aircraft on it is in the way.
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
		// Traffic at the far end of a long taxi is not a reason to keep the
		// aircraft at its gate. Out of Montreal AC21 asked to taxi and was told
		// "hold position, traffic on E" for an A321 more than a kilometre away,
		// and was never told to taxi after it. Ground watches
		// an aircraft it has sent as it goes, and stops it within 120 metres
		// of anything ahead (watchSpacing), so what the clearance itself has
		// to answer for is only what is near enough to meet before then.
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
			// Named, current, and not an aeroplane. It is on the pavement and
			// a pilot cannot be told to follow something this console can only
			// describe as a target, so the aircraft holds and is told there is
			// traffic.
			return blocker{track: track, where: where, why: "not_an_aircraft"}, trafficHold
		case track.Motion == contract.MotionMoving && track.GroundspeedKts >= opposingKts &&
			opposed(track.GroundTrackDeg, heading):
			return blocker{track: track, where: where, why: "opposing"}, trafficHold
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

// opposed reports two things travelling along one piece of pavement in
// opposite directions.
//
// A right angle is the boundary and it is deliberately generous: a taxiway is
// not straight, a target's reported track wanders, and the question being asked
// is "is this coming at me" rather than "what is its heading". Anything within
// ninety degrees of the way the route runs is going the same way.
func opposed(trackDeg, routeDeg float64) bool {
	difference := math.Mod(math.Abs(trackDeg-routeDeg), 360)
	if difference > 180 {
		difference = 360 - difference
	}
	return difference > 90
}

// onSurfaceWith reports whether a target is on the same surface as the aircraft
// being taxied.
//
// Weight on wheels is the answer where the return carries it. Where it does not
// — an older console's track, a feed that reports no such thing — a target at
// this aircraft's own altitude is on this aircraft's own airport, and one well
// above it is flying.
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
// a controller would say it.
// It also answers which way the route runs there, so a target's own direction
// can be compared with the direction the aircraft will be going.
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

// placeName is what a pilot would call a place on the field, or nothing.
//
// Never the node's identifier. That is the diagram's key for a point and means
// nothing on the radio: at CYYZ DAL114 was told "hold position, traffic on
// n448". A place the field never named is said as the taxiway it lies on, when
// every segment through it is one taxiway, and otherwise is not said at all.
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
	// Flat-earth projection over a taxiway segment: a few hundred metres, where
	// the error is centimetres and the alternative is a great-circle solve per
	// track per segment on every turn.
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
	// How far along the segment the nearest point is, clamped to its ends so a
	// target beyond one end is measured from that end rather than from the line
	// the segment happens to lie on.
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
// controller would say it. The conflict carries node identifiers because that
// is what pavement is keyed by; this is the only place that turns one back into
// something a pilot would recognise.
//
// An intersection joining two taxiways is on neither by name, so it is named
// by the taxiway the other aircraft is coming along it, which is the one the
// pilot should look down, and failing that the one it is leaving by. Into
// Atlanta DAL1237 was held twice with "hold position, traffic" because every
// conflict was a junction.
func conflictPlace(field *diagram, zone contract.SurfaceZone) string {
	if field == nil {
		return ""
	}
	if from, to, isSegment := zone.Between(); isSegment {
		if taxiway, named := field.taxiwayBetween(from, to); named {
			return taxiway
		}
		if taxiway, named := field.taxiwayBetween(to, from); named {
			return taxiway
		}
	}
	if node, isPoint := zone.At(); isPoint {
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
