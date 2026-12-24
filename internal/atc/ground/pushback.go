package ground

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Pushback (#1068).
//
// Ground used to refuse a pushback as the ramp's business (FAA JO 7110.65
// 3-7-2 puts it in the nonmovement area). Nothing here publishes a ramp
// position, though, and once the console flew its own aircraft out of gates
// nobody was deciding who pushed when: two aircraft at neighbouring stands
// could push into one another, or into an aircraft taxiing past behind them.
// So Ground approves the push, the way a combined ground and apron position
// does at a field with no apron control (ICAO Doc 4444 12.3.4.6 "PUSH BACK
// APPROVED"; Canadian practice adds the direction to face).
//
// A push is movement authority over pavement like a taxi, and it takes the
// pavement the same way: the lead-in it is pushed along and the junction it
// is swung round on are reserved in the shared surface authority before it is
// approved, and an aircraft on that pavement, or moving near the junction,
// holds it. A held push is approved unasked when the pavement clears.

const (
	// atStandMeters is how close to a stand an aircraft is to be standing on
	// it: a stand's point is its nose wheel, and a long fuselage parks well
	// off it.
	atStandMeters = 40.0
	// pushMaxMeters bounds the lead-in a push follows: a tug pushes an
	// aircraft onto the taxiway behind it, not across the apron.
	pushMaxMeters = 150.0
	// pushClearMeters is how near the junction a moving aircraft has to be to
	// stop a push onto it: a taxiing aircraft covers this in under twenty
	// seconds, less than a push takes.
	pushClearMeters = 120.0
	// pushStoppedMeters is how close to the end of its push an aircraft has
	// to be to have finished it. A tug swings the tail out along the taxiway
	// past the junction so the nose faces the way it will taxi, up to thirty
	// metres where the push runs straight on (motion.PushSwingM): at 25,
	// ACA465 stopped 29.8 metres past Ottawa's junction was taken for still
	// being pushed, and was never expected to call for taxi.
	pushStoppedMeters = 45.0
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
	path   []string
	facing float64
	tail   string
}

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
// the stand along the segments to the first junction, never further than
// pushMaxMeters. Nothing where the way off is ahead of the nose, which is a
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
	facing := ""
	if destination, found := field.destination(m.inUse(ctx, input)); found {
		// The route to the runway in use from the end of the push, not
		// starting back the way the aircraft came.
		at := field.nodes[end]
		away := facingFrom(field.nodes[came], at)
		if route, _, routed := field.route(end, away, destination.candidates, destination.fromThreshold); routed && len(route) > 0 {
			facing = route[0].To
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
		facing: nose,
		tail:   compassPoint(nose + 180),
	}, true
}

// facingFrom is an aircraft at `at` that came from `from`, pointed anywhere
// but back the way it came: a route from the end of a push may leave in any
// direction the tug can swing the aircraft to, which is any but back up the
// lead-in.
func facingFrom(from, at contract.SurfaceNode) facing {
	position := at.Position()
	return facing{known: true, at: at.Position(), headingDeg: math.Mod(position.BearingTo(from.Position())+180, 360)}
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
	hold := func(where, why string) (contract.Outcome, bool, error) {
		approval.Held = where
		already := state.Pushback != nil && !state.Pushback.Approved
		if !asked && already {
			return contract.Outcome{NoActionReason: "ground_pushback_still_held"}, false, nil
		}
		rec.Add(eventPushbackHeld, pushbackHeld{Approval: approval, Why: why})
		outcome, err := rec.instruct(input, contract.CategoryInstruction, pushbackHeldWords(callsign, where),
			[]contract.Element{contract.Actionless(contract.ElementHoldPosition)})
		return outcome, false, err
	}
	if where, why, blocked := pushBlocked(field, input, plan); blocked {
		return hold(where, why)
	}
	zones := pushZones(input.Station.Facility, input.Flight.ID, input.Since().Add(routeAuthority), plan.path)
	if m.zones != nil {
		reservation, err := m.zones.Reserve(ctx, zones)
		if err != nil {
			// Authority this console cannot reach is not permission.
			return hold("", "authority_unreachable")
		}
		if !reservation.Granted {
			where := ""
			where = conflictsPlace(field, reservation.Conflicts)
			return hold(where, "reserved")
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
	if stand, standing := field.standAt(ownship); standing && stand.Name == approval.Stand {
		// Approved and not moved yet: the tug is still being connected.
		// Only the stand it was pushed from says that. Out of Ottawa's Gate
		// 28 Porter 277 was pushed back and stopped 34 metres from Gate 30's
		// point, beside its own push's end, and was taken for an aircraft
		// still waiting for its tug: Ground never expected its taxi call and
		// it sat holding Gate 28's lead-in for twelve minutes.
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
// junction its nose is left pointing at.
//
// Into Toronto on 2 December FJO67M was pushed off Ramp 248 to face the
// junction Gate 193's lead-in ends on, and sixteen seconds later ROU1701 was
// pushed off Gate 193 onto it. The pushes held different segments, so neither
// refused the other, and the two aircraft stood 40 metres apart, each in the
// other's way, until nothing on the field could move them. The junction ahead
// of the nose is where the aircraft goes next, and nobody is put there.
func pushZones(facility, flightID string, until time.Time, path []string) []contract.SurfaceZone {
	zones := contract.ZonesAlong(facility, flightID, "pushback", until, path)
	if faced, found := facedJunction(facility, flightID, until, path); found {
		zones = append(zones, faced)
	}
	return zones
}

// facedJunction is the junction a push leaves the nose pointing at: entered
// from the end of the push, by a way out not yet known. An exit that is not
// known matches nobody else's, so any other traversal of the junction is
// refused while the push holds it, and the push is refused while anybody
// else does.
func facedJunction(facility, flightID string, until time.Time, path []string) (contract.SurfaceZone, bool) {
	if len(path) < 2 {
		return contract.SurfaceZone{}, false
	}
	zone := contract.Intersection(facility, flightID, path[len(path)-2], path[len(path)-1], "")
	zone.Purpose, zone.Until = "pushback", until
	return zone, true
}
