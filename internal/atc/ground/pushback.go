package ground

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Pushback.
//
// FAA JO 7110.65 3-7-2 leaves the nonmovement area to the ramp, but no ramp
// position is published here, and somebody has to keep aircraft at neighbouring
// stands from pushing into each other or into passing traffic. So Ground
// approves the push, as a combined ground and apron position does at a field
// with no apron control (ICAO Doc 4444 12.3.4.6 "PUSH BACK APPROVED"; Canadian
// practice adds the direction to face).
//
// A push is movement authority over pavement like a taxi. The lead-in it is
// pushed along and the junction it is swung round on are reserved in the shared
// surface authority before it is approved, and an aircraft on that pavement, or
// moving near the junction, holds it. A held push is approved unasked when the
// pavement clears.

const (
	// atStandMeters is how close to a stand an aircraft is to be standing on
	// it: a stand's point is its nose wheel, and a long fuselage parks well
	// off it.
	atStandMeters = 40.0
	// onStandMeters is how close to a stand one that Ground has told to hold is parked on it,
	// and one beside the way is in nobody's. SKW5082 held at Denver 35 metres short of its own,
	// and every aircraft that had stopped there itself stood within 12. It is measured from
	// the nose gear, which is what stands on the stand's point: the aircraft reports itself
	// behind that, a 777 by 28 metres (diagram.noseGearMeters).
	onStandMeters = 15.0
	// pushMaxMeters bounds the lead-in a push follows: a tug pushes an
	// aircraft onto the taxiway behind it, not across the apron.
	pushMaxMeters = 150.0
	// pushClearMeters is how near the junction a moving aircraft has to be to
	// stop a push onto it: a taxiing aircraft covers this in under twenty
	// seconds, less than a push takes.
	pushClearMeters = 120.0
	// pushStoppedMeters is how close to the end of its push an aircraft has to
	// be to have finished it. A tug swings the tail out along the taxiway past
	// the junction so the nose faces the way it will taxi, up to thirty metres
	// where the push runs straight on (motion.PushSwingM), so this has to be
	// wider than that.
	pushStoppedMeters = 45.0
	// pushBegunMeters is how far an aircraft has to be from where its push was
	// approved for the push to have begun.
	pushBegunMeters = 10.0
	// pushMovingKts is the speed at which a pushed aircraft is still moving.
	pushMovingKts = 0.5
)

// PushbackApproval is a push this position approved, or is holding until the
// pavement clears.
type PushbackApproval struct {
	ID    string `json:"id"`
	Stand string `json:"stand"`
	// Path is the stand, the nodes pushed through, and last the node the nose
	// is turned toward: the pavement the push holds.
	Path []string `json:"path"`
	// Tail is the direction the tail is pushed: "north", "east", "south",
	// "west".
	Tail     string `json:"tail,omitempty"`
	Approved bool   `json:"approved,omitempty"`
	// Held is the place the push was held for traffic at, as said.
	Held string    `json:"held,omitempty"`
	At   time.Time `json:"at"`
	// From is where the aircraft was when the push was approved, which says
	// whether it has moved. Nil where that was not recorded.
	From *geo.Point `json:"from,omitempty"`
	// AheadOf is the taxis this push was let out in front of, which wait for it.
	AheadOf []string `json:"ahead_of,omitempty"`
}

// end is the node the push ends on.
func (p *PushbackApproval) end() string {
	if len(p.Path) < 2 {
		return ""
	}
	return p.Path[len(p.Path)-2]
}

// pushPlan is the way an aircraft is pushed off its stand.
type pushPlan struct {
	stand contract.SurfaceNode
	// path is the stand, the nodes the push goes through to the taxiway, and
	// the node the nose ends facing.
	path []string
	// onward is the way to the runway from the end of the push, or nothing where
	// there is no runway to go to.
	onward []string
	facing float64
	tail   string
	// noseToNose is that every way out runs into the nose of an aircraft
	// already pushed.
	noseToNose bool
}

// pushWatchMeters is how far off an aircraft already pushed is looked for when
// choosing which way to face a push: longer than the lane between two
// concourses. One further off has gone before this one gets there.
const pushWatchMeters = 500.0

// standAt is the stand the aircraft is standing on, if it is on one.
func (d *diagram) standAt(ownship contract.AircraftState) (contract.SurfaceNode, bool) {
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() || !ownship.OnGround {
		return contract.SurfaceNode{}, false
	}
	best, bestMeters := contract.SurfaceNode{}, math.MaxFloat64
	for _, node := range d.surface.Nodes {
		if node.Kind != contract.SurfaceParking {
			continue
		}
		if meters := ownshipPosition.SurfaceMeters(node.Position()); meters < bestMeters {
			best, bestMeters = node, meters
		}
	}
	return best, bestMeters <= atStandMeters
}

// leadIn is the way off a stand behind an aircraft facing headingDeg: from
// the stand along the segments to the first junction, or to where the taxi
// line ends (lineEnds), never further than pushMaxMeters. Nothing where the way off is ahead of the nose, which is a
// stand the aircraft taxis out of.
func (d *diagram) leadIn(stand contract.SurfaceNode, headingDeg float64) ([]string, bool) {
	behind, worst := "", -1.0
	for _, edge := range d.out[stand.ID] {
		next, found := d.nodes[edge.To]
		if !found {
			continue
		}
		standPosition := stand.Position()
		off := headingDifference(standPosition.BearingTo(next.Position()), headingDeg)
		if off > worst {
			behind, worst = edge.To, off
		}
	}
	if behind == "" || worst <= reverseDeg {
		return nil, false
	}
	path := []string{stand.ID, behind}
	standPosition := stand.Position()
	node := d.nodes[behind]
	meters := standPosition.SurfaceMeters(node.Position())
	for meters < pushMaxMeters {
		at := path[len(path)-1]
		var onward []string
		for _, edge := range d.out[at] {
			// Other stands joined to the same node are not a way on.
			if edge.To != path[len(path)-2] && d.nodes[edge.To].Kind != contract.SurfaceParking {
				onward = append(onward, edge.To)
			}
		}
		if len(onward) != 1 || d.nodes[at].Kind != contract.SurfaceTaxiway {
			// A junction, the end of the line, or something that is not
			// plain taxiway: the push ends here.
			break
		}
		next := onward[0]
		if lineEnds(d.nodes[path[len(path)-2]], d.nodes[at], d.nodes[next]) {
			break
		}
		node := d.nodes[at]
		nodePosition := node.Position()
		nextNode := d.nodes[next]
		meters += nodePosition.SurfaceMeters(nextNode.Position())
		if meters > pushMaxMeters {
			break
		}
		path = append(path, next)
	}
	return path, true
}

// pushCornerDeg is how sharply the only way on has to turn, from the way the
// push arrives, for the push to end there.
const pushCornerDeg = 60

// lineEnds is whether the lead-in meets a taxiway where its line stops: no
// junction, only the line turning sharply away to one side. The aircraft is
// swung there, tail past the end of the line, and taxis off along it. Pushed on
// along the line instead, it would have to turn right round to leave. A turn
// past pushTurnDeg is a hairpin, which a push cannot be swung to face.
func lineEnds(from, at, next contract.SurfaceNode) bool {
	turn := headingDifference(bearingBetween(from, at), bearingBetween(at, next))
	return turn > pushCornerDeg && turn <= pushTurnDeg
}

// pushOff plans the push for an aircraft standing on a stand: back along the
// lead-in, and swung so the nose faces the way the route to the runway leaves
// the taxiway. Nothing where the aircraft taxis out forward or the field
// offers no way on from the end of the push.
func (m *Module) pushOff(ctx context.Context, field *diagram, input contract.Input) (pushPlan, bool) {
	stand, standing := field.standAt(input.World.Ownship)
	if !standing {
		return pushPlan{}, false
	}
	path, needed := field.leadIn(stand, input.World.Ownship.HeadingDeg)
	if !needed {
		return pushPlan{}, false
	}
	end, came := path[len(path)-1], path[len(path)-2]
	facing, noseToNose := "", false
	var onward []string
	if destination, found := field.destination(m.inUse(ctx, input)); found {
		// The route to the runway in use from the end of the push, not starting
		// back the way the aircraft came, and by the way the taxi will be planned.
		field := field.directed(m.fieldRunway(ctx, input))
		at := field.nodes[end]
		away := facingFrom(field.nodes[came], at)
		if route, _, routed := field.route(end, away, destination.candidates, destination.fromThreshold); routed && len(route) > 0 {
			facing, onward = route[0].To, nodeIDs(end, route)
			if noses := m.nosesAlong(ctx, field, input, nodeIDs(end, route)); len(noses) > 0 {
				other, _, clear := field.avoiding(noses).route(end, away, destination.candidates, destination.fromThreshold)
				if noseToNose = !clear || len(other) == 0; !noseToNose {
					facing, onward = other[0].To, nodeIDs(end, other)
				}
			}
		}
	}
	if facing == "" {
		// No runway to point at: along the taxiway the way that turns least.
		best := math.MaxFloat64
		for _, edge := range field.out[end] {
			if edge.To == came || field.nodes[edge.To].Kind == contract.SurfaceParking {
				continue
			}
			turn := headingDifference(bearingBetween(field.nodes[came], field.nodes[end]), bearingBetween(field.nodes[end], field.nodes[edge.To]))
			if turn < best {
				facing, best = edge.To, turn
			}
		}
	}
	if facing == "" || facing == came {
		return pushPlan{}, false
	}
	nose := bearingBetween(field.nodes[end], field.nodes[facing])
	return pushPlan{
		stand:  stand,
		path:   append(path, facing),
		onward: onward,
		facing: nose,
		tail:   compassPoint(nose + 180),

		noseToNose: noseToNose,
	}, true
}

// nosesAlong is where a route runs the wrong way over the pavement an aircraft
// near by was pushed to face along. Two pushed into one lane facing each other
// each wait for the other to go, and at Atlanta stood there for half an hour
// with the aircraft behind them. A push keeps its pavement until its taxi, so
// the authority knows which way it faces before it has finished turning.
func (m *Module) nosesAlong(ctx context.Context, field *diagram, input contract.Input, path []string) []geo.Point {
	if m.zones == nil {
		return nil
	}
	mine := map[string]string{}
	for _, zone := range contract.ZonesAlong("", "", "", time.Time{}, path) {
		mine[zone.Place] = zone.Movement
	}
	ownship := input.World.Ownship.Position()
	var noses []geo.Point
	for _, track := range input.World.Tracks {
		if track.FlightID == "" || track.FlightID == input.Flight.ID || !onSurfaceWith(track, input.World.Ownship) ||
			ownship.SurfaceMeters(track.Position()) > pushWatchMeters {
			continue
		}
		held, err := m.zones.Held(ctx, input.Station.Facility, track.FlightID)
		if err != nil {
			continue
		}
		for _, zone := range held {
			from, to, segment := zone.Between()
			movement, shared := mine[zone.Place]
			if zone.Purpose != "pushback" || !segment || !shared || movement == zone.Movement {
				continue
			}
			a, b := field.nodes[from], field.nodes[to]
			noses = append(noses, geo.At((a.LatitudeDeg+b.LatitudeDeg)/2, (a.LongitudeDeg+b.LongitudeDeg)/2))
		}
	}
	return noses
}

// pushTurnDeg is how far the nose may be left pointing from the way the aircraft was
// pushed. Past a right angle is the smaller turn on the tug, because the aircraft was
// nose in to its stand; past this it has hardly been turned onto the taxiway at all.
const pushTurnDeg = 135

// facingFrom is an aircraft at `at` that came from `from`, pointed anywhere
// but back the way it came: a route from the end of a push may leave in any
// direction the tug can swing the aircraft to, which is any but back up the
// lead-in.
func facingFrom(from, at contract.SurfaceNode) facing {
	position := at.Position()
	return facing{known: true, at: at.Position(), withinDeg: pushTurnDeg,
		headingDeg: math.Mod(position.BearingTo(from.Position())+180, 360)}
}

// compassPoint is the nearest of the four cardinal directions to a true
// bearing, as a tail direction is said.
func compassPoint(deg float64) string {
	deg = math.Mod(math.Mod(deg, 360)+360, 360)
	switch {
	case deg < 45 || deg >= 315:
		return "north"
	case deg < 135:
		return "east"
	case deg < 225:
		return "south"
	default:
		return "west"
	}
}

// pushbackElement is the push as an element, resolved to points.
func pushbackElement(field *diagram, plan pushPlan) contract.Element {
	e := contract.Element{Kind: contract.ElementPushback, Fix: plan.stand.Name}
	for _, id := range plan.path[:len(plan.path)-1] {
		node := field.nodes[id]
		e.Route = append(e.Route, geo.At(node.LatitudeDeg, node.LongitudeDeg))
	}
	facing := plan.facing
	e.FacingDeg = &facing
	return e
}

// pushback answers a pilot asking to push.
func (m *Module) pushback(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	if state.Taxi != nil {
		// Already given a taxi: whatever got them off the stand, it is not
		// a push this position is approving now.
		return rec.speak(input, contract.CategoryAdvisory, pushbackNotNeededWords(callsign))
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		return rec.noDiagram(input, issue)
	}
	if yetToPark(field, state, input) {
		rec.Add(eventPushbackRefused, pushbackRefused{Reason: "just_landed"})
		return rec.speak(input, contract.CategoryAdvisory, pushbackNotNeededWords(callsign))
	}
	plan, needed := m.pushOff(ctx, field, input)
	if !needed {
		rec.Add(eventPushbackRefused, pushbackRefused{Reason: "not_needed"})
		return rec.speak(input, contract.CategoryAdvisory, pushbackNotNeededWords(callsign))
	}
	outcome, _, err := m.approvePushback(ctx, rec, state, input, field, plan, true)
	return outcome, err
}

// approvePushback approves the push where its pavement is clear and holds it
// where it is not. A held push already told to hold is not told again:
// approved reports whether it went.
func (m *Module) approvePushback(ctx context.Context, rec *recorder, state State, input contract.Input, field *diagram, plan pushPlan, asked bool) (contract.Outcome, bool, error) {
	callsign := input.Flight.Callsign
	approval := PushbackApproval{
		ID: input.TransmissionID(), Stand: plan.stand.Name, Path: plan.path, Tail: plan.tail, At: input.Since(),
	}
	if from := input.World.Ownship.Position(); from.Usable() {
		approval.From = &from
	}
	hold := func(where, why string, by ...string) (contract.Outcome, bool, error) {
		approval.Held = where
		already := state.Pushback != nil && !state.Pushback.Approved
		if !asked && already {
			return contract.Outcome{NoActionReason: "ground_pushback_still_held"}, false, nil
		}
		rec.Add(eventPushbackHeld, pushbackHeld{Approval: approval, Why: why, By: by})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, pushbackHeldWords(callsign, where),
			[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
		return outcome, false, err
	}
	if where, why, blocked := pushBlocked(field, input, plan); blocked {
		return hold(where, why)
	}
	if plan.noseToNose {
		// Held until the one facing this way has taxied out.
		return hold("", "nose_to_nose")
	}
	zones := pushZones(input.Station.Facility, input.Flight.ID, input.Since().Add(routeAuthority), plan.path)
	if m.zones != nil {
		// Nor onto pavement a taxi goes over after the crossing it is waiting for.
		// The marks are asked for and not kept: once pushed, it is the pavement
		// itself that refuses a taxi.
		marks := append(marked(zones, "pushback"), waitingMarks(givenBack, zones)...)
		marks = append(marks, waitingMarks(wanted, zones)...)
		reservation, err := m.zones.Reserve(ctx, append(slices.Clone(zones), marks...))
		if err != nil {
			// Authority this console cannot reach is not permission.
			return hold("", "authority_unreachable")
		}
		if reservation.Granted {
			places := make([]string, 0, len(marks))
			for _, mark := range marks {
				places = append(places, mark.Place)
			}
			_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, places...)
		} else if !m.pushedClear(ctx, input, plan, zones, reservation.Conflicts) {
			ahead := false
			if approval.AheadOf, ahead = m.pushAheadOf(ctx, field, input, plan, reservation.Conflicts); !ahead {
				return hold(conflictsPlace(field, reservation.Conflicts), "reserved", refusedBy(input, reservation.Conflicts)...)
			}
		}
	}
	approval.Approved = true
	rec.Add(eventPushbackApproved, pushbackApproved{Approval: approval})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, pushbackApprovedWords(callsign, plan.tail),
		[]contract.Element{pushbackElement(field, plan)})
	return outcome, true, err
}

// pushBlocked is traffic on the pavement a push would use, or moving near
// the junction it ends on. Any aircraft there holds the push: unlike a taxi,
// a push has nobody to follow.
func pushBlocked(field *diagram, input contract.Input, plan pushPlan) (string, string, bool) {
	if ahead, traffic := blockingTraffic(field, input, plan.path, input.Since(), nil); traffic != trafficClear {
		return ahead.where, "on_pavement:" + ahead.why, true
	}
	end := field.nodes[plan.path[len(plan.path)-2]]
	for _, track := range input.World.Tracks {
		if track.FlightID == input.Flight.ID || !onSurfaceWith(track, input.World.Ownship) {
			continue
		}
		if track.Motion != contract.MotionMoving || !track.Fresh(input.Since(), trafficFreshness) {
			continue
		}
		endPosition := end.Position()
		if endPosition.SurfaceMeters(track.Position()) <= pushClearMeters {
			return placeName(field, end), "moving_near", true
		}
	}
	return "", "", false
}

// resumeHeldPushback approves a held push once its pavement clears, unasked:
// the pilot was told to expect it.
func (m *Module) resumeHeldPushback(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	if !input.World.Ownship.OnGround {
		return contract.Outcome{NoActionReason: "ground_pushback_aircraft_airborne"}, nil
	}
	if input.OccurredAt.Before(state.Pushback.At) {
		// A report from before the hold, handled after it. Words are said in the
		// order of what prompted them, so an approval given on it would be said
		// first, and the hold after it would stop the push for good.
		return contract.Outcome{NoActionReason: "ground_pushback_still_held"}, nil
	}
	field, issue := m.field(ctx, input)
	if field == nil {
		return contract.Outcome{NoActionReason: "ground_pushback_no_diagram:" + issue}, nil
	}
	plan, needed := m.pushOff(ctx, field, input)
	if !needed {
		rec := &recorder{}
		rec.Add(eventPushbackWithdrawn, pushbackWithdrawn{ID: state.Pushback.ID, Reason: "not_at_stand"})
		return rec.Silent("ground_pushback_no_longer_needed")
	}
	rec := &recorder{}
	outcome, approved, err := m.approvePushback(ctx, rec, state, input, field, plan, false)
	if err != nil || approved {
		return outcome, err
	}
	return contract.Outcome{NoActionReason: "ground_pushback_still_held"}, nil
}

// pushing is an aircraft still being pushed on the push it was approved: not
// yet stopped at the end of it.
func pushing(field *diagram, approval PushbackApproval, ownship contract.AircraftState) bool {
	if !approval.Approved {
		return false
	}
	if ownship.GroundspeedKts > pushMovingKts {
		return true
	}
	end, found := field.nodes[approval.end()]
	ownshipPosition := ownship.Position()
	if !found || !ownshipPosition.Usable() {
		return false
	}
	if approval.From != nil {
		// Approved and not moved yet: the tug is still being connected. Being
		// near the stand does not say so, because a short push ends near it.
		if approval.From.SurfaceMeters(ownshipPosition) < pushBegunMeters {
			return true
		}
	} else if stand, standing := field.standAt(ownship); standing && stand.Name == approval.Stand {
		return true
	}
	return ownshipPosition.SurfaceMeters(end.Position()) > pushStoppedMeters &&
		ownshipPosition.SurfaceMeters(end.Position()) <= pushMaxMeters
}

// releasePushback gives back the pavement a push held that the taxi after it
// does not need.
func (m *Module) releasePushback(ctx context.Context, input contract.Input, state State, taxi []string) {
	if state.Pushback == nil || !state.Pushback.Approved {
		return
	}
	m.releaseSuperseded(ctx, input, state.Pushback.Path, taxi)
	if m.zones == nil {
		return
	}
	// Somebody still standing there is seen on the pavement (pushBlocked).
	var stops []string
	for _, zone := range pushStops(input.Station.Facility, input.Flight.ID, time.Time{}, state.Pushback.Path) {
		stops = append(stops, zone.Place)
	}
	if len(stops) > 0 {
		_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, stops...)
	}
	// The junction the push faced, unless the taxi goes through it and has
	// taken it for itself.
	faced, found := facedJunction(input.Station.Facility, input.Flight.ID, time.Time{}, state.Pushback.Path)
	if !found {
		return
	}
	for _, zone := range contract.ZonesAlong(input.Station.Facility, input.Flight.ID, "taxi", time.Time{}, taxi) {
		if zone.Place == faced.Place {
			return
		}
	}
	_ = m.zones.Release(ctx, input.Station.Facility, input.Flight.ID, faced.Place)
}

// pushZones is the pavement a push holds: the way it is pushed, and the
// junction its nose is left pointing at. The junction is where the aircraft
// goes next, and without it two pushes over different segments could leave
// their aircraft blocking each other.
func pushZones(facility, flightID string, until time.Time, path []string) []contract.SurfaceZone {
	zones := contract.ZonesAlong(facility, flightID, "pushback", until, path)
	if faced, found := facedJunction(facility, flightID, until, path); found {
		zones = append(zones, faced)
	}
	return append(zones, pushStops(facility, flightID, until, path)...)
}

// pushedOnto marks a place only pushes contend for.
const pushedOnto = "pushed onto "

// pushStops is each point a push goes over, ends on or faces, held against every
// other push, from the same stand too. Two ways onto one point that leave it alike are a
// merge, which two taxis may make one behind the other. A pushed aircraft stops
// there, so two pushes may not. It is a place of its own so that a taxi past
// the point is refused by nothing it was not refused by before.
func pushStops(facility, flightID string, until time.Time, path []string) []contract.SurfaceZone {
	var zones []contract.SurfaceZone
	for i := 1; i < len(path); i++ {
		// Entered as no other flight does and with no exit, so it merges with nobody
		// (facedJunction). Entered from the stand, the next push off it was the same
		// movement, and went out onto the aircraft still standing there (G187).
		zone := contract.Intersection(facility, flightID, flightID, pushedOnto+path[i], "")
		zone.Purpose, zone.Until = "pushback", until
		zones = append(zones, zone)
	}
	return zones
}

// facedJunction is the junction a push leaves the nose pointing at: entered
// from the end of the push, by a way out not yet known. An exit that is not
// known matches nobody else's, so any other traversal of the junction is
// refused while the push holds it, and the push is refused while anybody
// else does, but for a taxi it can go out in front of (pushAheadOf).
func facedJunction(facility, flightID string, until time.Time, path []string) (contract.SurfaceZone, bool) {
	if len(path) < 2 {
		return contract.SurfaceZone{}, false
	}
	zone := contract.Intersection(facility, flightID, path[len(path)-2], path[len(path)-1], "")
	zone.Purpose, zone.Until = "pushback", until
	return zone, true
}
