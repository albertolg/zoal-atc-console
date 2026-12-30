package motion

// A flight: one aircraft's phase, steerer and targets, stepped through time. It
// covers what lies between an instruction and the aircraft's path: the take-off
// roll and lift-off, the climb out, the legs flown in turn, the final, the
// touchdown and the rollout. Each instruction is a method, called by the pilot
// when it acts on what it heard, with the places already resolved (a fix's
// position, a runway's threshold).

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Phase is where in its flight an aircraft is.
type Phase string

const (
	PhaseParked   Phase = "parked"
	PhasePushback Phase = "pushback"
	PhaseTaxiing  Phase = "taxiing"
	PhaseLinedUp  Phase = "lined_up"
	PhaseTakeoff  Phase = "takeoff"
	PhaseAirborne Phase = "airborne"
	PhaseFinal    Phase = "final"
	PhaseRollout  Phase = "rollout"
	PhaseStopped  Phase = "stopped"
)

// Runway is one end of a runway as an aircraft uses it: where it begins, the
// direction along it (true), and its elevation.
type Runway struct {
	Ident       string
	Threshold   Point
	CourseDeg   float64
	ElevationFt float64
	// LengthM is from this end to the other; 0 where it is not known.
	LengthM float64 `json:",omitempty"`
}

// Heights, speeds and steering of each phase.
const (
	// NoLevelClimbFt is how high above the runway a departure cleared to no
	// level, and given no SID that publishes one, climbs.
	NoLevelClimbFt = 3000.0
	// TurnAfterTakeoffFt is the height above the runway before the aircraft
	// turns off the runway heading onto its first leg or heading.
	TurnAfterTakeoffFt = 400.0
	// SpeedLimitFt is where the 250 kt limit ends.
	SpeedLimitFt  = 10000.0
	SpeedLimitKts = 250.0
	// EnRouteIASKts is the airspeed flown above it, up and down, with none
	// assigned. In 4,818 flights recorded on 9 December 2026 the median
	// groundspeed of a jet from 12,000 to 28,000 feet was within 25 knots of this.
	EnRouteIASKts = 280.0
	// RolloutPerNM and RolloutCutDeg are how hard a rollout steers back to
	// the centreline: degrees per mile off it, and at most.
	RolloutPerNM  = 400.0
	RolloutCutDeg = 10.0
	// TouchdownFt is how near the runway elevation the wheels are on it. The
	// final flares onto the runway (TouchdownFPM), so this only absorbs the
	// last fraction of a step; anything larger would cut the flare short.
	TouchdownFt = 1.0
	// GoAroundFt is how high above the field a go-around climbs.
	GoAroundFt = 3000.0
)

// Flight is one aircraft flying.
type Flight struct {
	State State
	Perf  Performance
	Phase Phase

	// targets is what the autopilot holds; steerer what it steers by, with
	// legs queued behind it.
	targets Targets
	steerer Steerer
	legs    []Steerer
	taxi    *Taxi
	push    *Push
	final   *FinalApproach
	// now is what the flight has been told and how far it has got with it.
	now Progress
	// traffic is the other aircraft around this one as they were last
	// stepped, which a taxi keeps its distance from.
	traffic []Neighbour
	// exit finds the way off the runway once the rollout has slowed: off
	// now.ExitRunway at now.ExitAirport, kept as names so a snapshot can
	// carry it and Restore can find the way again.
	exit func(position Point, headingDeg float64) []Point
	// exitPlan is the way off the runway a rollout is slowing for: the
	// taxi route from where it leaves the centreline, the speed it turns
	// off at and how far before that point the turn begins. planned is a
	// rollout that has looked for one.
	exitPlan           []Point
	exitKts, exitLeadM float64
	planned            bool
	// weighed is the planned exit having been looked at again from near it.
	weighed bool
}

// Toward sets where the aircraft's own navigation takes it.
func (f *Flight) Toward(p Point) { f.now.Toward, f.now.HasToward = p, true }

// Route sets the filed route the aircraft's own navigation flies, point by
// point, on its way to toward. It joins the route at the leg it is nearest,
// so an aircraft taken over in the air rejoins the route ahead of it rather
// than turning back for the start.
func (f *Flight) Route(points []Point) {
	at := f.State.Position
	start, nearest := 0, math.Inf(1)
	if len(points) > 0 {
		nearest = DistanceNM(at, points[0])
	}
	for i := 1; i < len(points); i++ {
		if away := distanceToLegNM(points[i-1], points[i], at); away < nearest {
			start, nearest = i, away
		}
		if away := DistanceNM(at, points[i]); !f.State.OnGround && i < len(points)-1 && away < nearest {
			// At a corner, abeam neither leg. ownNavigation lets the point go when
			// it is reached or passed. One still on the ground has all of it to fly,
			// though its departure may lead back past a later point.
			start, nearest = i, away
		}
	}
	if n := len(points); n >= 2 {
		// Beyond the last point along the leg into it, and nearer it than
		// anything else, none of the route is ahead. Without this an aircraft
		// past the end would be abeam no leg and could turn back for the start.
		last, before := points[n-1], points[n-2]
		if AlongTrackNM(before, last, at) >= DistanceNM(before, last) && DistanceNM(at, last) < nearest {
			start = n
		}
	}
	f.now.Route = append([]Point(nil), points[start:]...)
	f.now.RouteFrom = at
	if start > 0 {
		f.now.RouteFrom = points[start-1]
	}
}

// distanceToLegNM is how far p is from the leg from a to b, where p is
// abeam it by more than a mile from either end; +Inf where it is not,
// because an aircraft at or beyond an end is nearer that point than the
// leg, and Route weighs the point on its own.
func distanceToLegNM(a, b, p Point) float64 {
	along := AlongTrackNM(a, b, p)
	if along <= 1 || along >= DistanceNM(a, b)-1 {
		return math.Inf(1)
	}
	return math.Abs(CrossTrackNM(a, b, p))
}

// RouteCaptureNM is how close to a route point the aircraft has reached it.
// Wider than a procedure fix's, because nothing here anticipates the turn.
const RouteCaptureNM = 2.0

// ownNavigation is where the aircraft's own navigation takes it: the next
// route point it has not passed, or toward. A point is passed when the
// aircraft is within RouteCaptureNM of it or already beyond it along the
// leg into it, which is how one flown past on a vector is let go.
func (f *Flight) ownNavigation() (Point, bool) {
	at := f.State.Position
	for len(f.now.Route) > 0 {
		head := f.now.Route[0]
		leg := DistanceNM(f.now.RouteFrom, head)
		if DistanceNM(at, head) < RouteCaptureNM || (leg > 0 && AlongTrackNM(f.now.RouteFrom, head, at) >= leg) {
			f.now.RouteFrom, f.now.Route = head, f.now.Route[1:]
			continue
		}
		return head, true
	}
	return f.now.Toward, f.now.HasToward
}

// OnStand is an aircraft parked on a stand, its nose gear on the stand's
// published point: the aircraft itself is that far back from it (nose.go).
func OnStand(stand Point, headingDeg, elevationFt float64, perf Performance) *Flight {
	return Parked(behindNoseGear(stand, headingDeg, perf.Size.NoseGearAheadM), headingDeg, elevationFt, perf)
}

// Parked is an aircraft standing parked where it is.
func Parked(position Point, headingDeg, elevationFt float64, perf Performance) *Flight {
	f := &Flight{
		State: State{Position: position, HeadingDeg: headingDeg, AltitudeFt: elevationFt, OnGround: true},
		Perf:  perf, Phase: PhaseParked,
	}
	f.settle()
	return f
}

// Airborne is an aircraft already flying: one the console takes over in the
// air, from where its recorded track has it.
func Airborne(s State, perf Performance) *Flight {
	s.OnGround = false
	f := &Flight{State: s, Perf: perf, Phase: PhaseAirborne, now: Progress{Cleared: s.AltitudeFt},
		targets: Targets{AltitudeFt: s.AltitudeFt, HasAltitude: true, SpeedKts: s.IndicatedKts(), HasSpeed: true}}
	f.settle()
	return f
}

// Taxi follows a route, stopping at each hold short until released. A taxi
// instruction is movement authority, so it cancels a "hold position" given
// before it.
func (f *Flight) Taxi(route, holdShort []Point) {
	f.taxi, f.push, f.State.Backward = NewTaxi(route, holdShort), nil, false
	f.taxi.now.NoseM = f.Perf.Size.NoseGearAheadM
	f.steerer, f.Phase, f.now.Paused, f.now.LiningUp = f.taxi, PhaseTaxiing, false, false
	f.now.ToStand, f.now.AtStand = false, false
}

// StoppedForTraffic reports a sustained motion stop on an otherwise clear taxi
// instruction. An assigned hold position or runway hold short needs no report.
func (f *Flight) StoppedForTraffic() bool {
	return f.Phase == PhaseTaxiing && f.taxi != nil && !f.now.Paused && f.taxi.now.TrafficStopSeconds >= 30
}

// Arrived is a flight that has landed and taxied in to a stand: its flying
// is over, and its pilot has nothing more to ask for.
func (f *Flight) Arrived() bool {
	return f.now.Landed && f.now.AtStand && f.Phase == PhaseStopped
}

// Pushback pushes the aircraft back from its stand along route, tail first,
// to end facing facingDeg (true), where it stops for its taxi.
func (f *Flight) Pushback(route []Point, facingDeg float64) {
	if !f.State.OnGround || len(route) < 2 {
		return
	}
	f.push, f.taxi, f.steerer = NewPush(pushFrom(f.State, route), f.State.HeadingDeg, facingDeg), nil, nil
	f.Phase, f.now.Paused = PhasePushback, false
	f.now.ToStand, f.now.AtStand = false, false
}

// Release lets a taxiing aircraft past the hold short it is at.
func (f *Flight) Release() {
	if f.taxi != nil {
		f.taxi.Release()
	}
}

// Holding is whether a taxiing aircraft is stopped at a hold short.
func (f *Flight) Holding() bool { return f.taxi != nil && f.taxi.Holding() }

// LineUpRollM is how far along the runway from where it entered an aircraft
// lining up stops.
const LineUpRollM = 60.0

// LineUp puts the aircraft on the runway where it is holding short of it,
// facing along it: onto the centreline at the point abeam the hold, and a short
// roll along it. An aircraft at an intersection departs from there, and the
// instruction does not name the intersection, so the hold the aircraft was
// taxied to is taken as its entry. Where the hold is before the threshold, it
// enters at the threshold.
//
// A line-up given before the aircraft reached the runway finishes the taxi
// route first and enters abeam its end. The line-up authorises it past one hold
// short, this runway's: the one it is stopped at or, still taxiing, the last on
// the route. Any before that is a crossing and still stops it.
//
// It ends a take-off clearance not used yet: the aircraft lines up and waits.
//
// Said again on the way there, it changes nothing about the way: the route, the
// hold short it was let past and any crossing before that stay as they are.
func (f *Flight) LineUp(runway Runway) {
	if f.Phase == PhaseTaxiing && f.now.LiningUp && f.now.Runway.Ident == runway.Ident {
		f.now.Rolling, f.now.Paused = false, false
		return
	}
	f.now.Runway, f.now.Rolling, f.now.LineUpHold = runway, false, nil
	var route, holds []Point
	from := f.State.Position
	if f.Phase == PhaseTaxiing && f.taxi != nil && !f.now.LiningUp {
		route, holds = f.taxi.Remaining()
		if len(route) > 0 {
			from = route[len(route)-1]
		}
		switch {
		case len(holds) == 0:
		case f.taxi.Holding():
			f.now.LineUpHold, holds = &holds[0], holds[1:]
		default:
			f.now.LineUpHold, holds = &holds[len(holds)-1], holds[:len(holds)-1]
		}
	} else if f.Phase == PhaseStopped && f.taxi != nil {
		// At the end of its taxi, which can be the hold line itself.
		if _, left := f.taxi.Remaining(); len(left) > 0 {
			f.now.LineUpHold = &left[len(left)-1]
		}
	}
	far := Destination(runway.Threshold, runway.CourseDeg, 1)
	entry := Destination(runway.Threshold, runway.CourseDeg, max(0, AlongTrackNM(runway.Threshold, far, from)))
	route = append(route, entry, Destination(entry, runway.CourseDeg, LineUpRollM/MetresPerNM))
	var stops []RunwayStop
	if f.taxi != nil {
		stops = f.taxi.now.Stops
	}
	f.taxi = NewTaxi(route, holds)
	f.taxi.now.Stops, f.taxi.now.NoseM = stops, f.Perf.Size.NoseGearAheadM
	f.steerer, f.Phase, f.now.Paused, f.now.LiningUp = f.taxi, PhaseTaxiing, false, true
}

// HoldPosition stops a taxi or a pushback where it is. It ends a take-off clearance
// not used yet: one short of the runway's hold line is back on its taxi, to stop
// there, and one past it stays where it stops until it is cleared again. An aircraft
// lined up waits as it did, and one on its take-off roll goes.
func (f *Flight) HoldPosition() {
	f.now.Paused, f.now.Rolling = true, false
	hold := f.now.LineUpHold
	if f.Phase != PhaseTaxiing || !f.now.LiningUp || hold == nil || !f.taxi.shortOf(f.State, *hold) {
		return
	}
	// The last two points are the way onto the runway (LineUp).
	taxi := &f.taxi.now
	taxi.Route = taxi.Route[:len(taxi.Route)-2]
	taxi.Next = min(taxi.Next, len(taxi.Route))
	taxi.Holds = append(taxi.Holds, *hold)
	f.now.LiningUp, f.now.LineUpHold = false, nil
}

// TakeOff rolls, lifts off at the rotate speed and climbs out on the runway
// heading to the cleared altitude, then flies the legs given (a SID) or the
// heading assigned.
func (f *Flight) TakeOff(runway Runway, clearedFt float64) {
	if clearedFt > 0 {
		f.now.Cleared = clearedFt
	}
	if f.Phase != PhaseLinedUp && f.State.OnGround {
		// Cleared from the hold short: onto the runway first, then the roll.
		f.LineUp(runway)
		f.now.Rolling = true
		return
	}
	f.now.Rolling, f.now.LiningUp = false, false
	f.now.Runway, f.Phase = runway, PhaseTakeoff
	f.steerer, f.taxi = nil, nil
	if clearedFt > 0 {
		f.now.Cleared = clearedFt
	}
	// No speed is assigned: the climb speed is its own (ownSpeedKts), and kept
	// here it would be held to the destination.
	f.targets = Targets{TrackDeg: runway.CourseDeg, HasTrack: true}
}

// BreakOff ends the approach being flown: present heading and speed, level,
// until the aircraft is given more. Unlike a go-around it flies no missed
// approach, because the controller says where it goes.
func (f *Flight) BreakOff() {
	if f.Phase != PhaseFinal {
		return
	}
	f.final, f.steerer, f.legs, f.now.Missed, f.Phase = nil, nil, nil, nil, PhaseAirborne
	f.now.LandingCleared, f.now.CircleDeg = false, 0
	f.now.HeadingDeg, f.now.HasHeading, f.now.HeadingTurn = f.State.HeadingDeg, true, contract.TurnEither
	f.now.Cleared = f.State.AltitudeFt
	f.targets = Targets{AltitudeFt: f.now.Cleared, HasAltitude: true, SpeedKts: f.State.GroundspeedKts, HasSpeed: true}
}

// Altitude assigns a level: a climb, a descent or one to maintain.
func (f *Flight) Altitude(ft float64) {
	f.now.Cleared, f.now.Via = ft, nil
	if f.Phase == PhaseAirborne {
		f.targets.AltitudeFt, f.targets.HasAltitude = ft, true
	}
}

// Heading assigns a heading, turned to the short way.
func (f *Flight) Heading(deg float64) { f.Turn(deg, contract.TurnEither) }

// Turn assigns a heading: the legs and any direct are dropped. It is turned to the
// way told, and the short way where no way was.
func (f *Flight) Turn(deg float64, way contract.TurnDirection) {
	f.now.HeadingDeg, f.now.HasHeading, f.now.HeadingTurn = Wrap360(deg), true, way
	f.steerer, f.legs, f.now.Via, f.now.CircleDeg = nil, nil, nil, 0
	f.now.UnableApproach = false
}

// passedHeadingDeg is how far past its heading an aircraft can be and still only
// turn back to it. One already turning when it was told can go through the heading
// before it acts, and flying the way told would then be nearly a full circle.
const passedHeadingDeg = 60.0

// beginTurn starts the turn to a heading assigned with a direction, once the
// aircraft is in the air to fly it. What is left of the turn is kept as a circle's
// is, so it goes on the way told however far round that is, and whatever ends a
// circle ends it.
func (f *Flight) beginTurn() {
	way := f.now.HeadingTurn
	f.now.HeadingTurn = contract.TurnEither
	if way == contract.TurnEither || !f.now.HasHeading {
		return
	}
	left := AngleDiff(f.State.HeadingDeg, f.now.HeadingDeg)
	switch {
	case way == contract.TurnRight && left < -passedHeadingDeg:
		left += 360
	case way == contract.TurnLeft && left > passedHeadingDeg:
		left -= 360
	}
	f.now.CircleDeg = left
}

// ThreeSixty flies one full circle, then goes on as before it. Anything that
// says where to go next ends it.
func (f *Flight) ThreeSixty(left bool) {
	if f.Phase != PhaseAirborne {
		return
	}
	f.now.CircleDeg = 360
	if left {
		f.now.CircleDeg = -360
	}
}

// circle turns a flight on a three-sixty: always toward a quarter turn further
// on, until less than that is left.
func (f *Flight) circle(t Targets) Targets {
	if f.now.CircleDeg != 0 {
		t.TrackDeg, t.HasTrack = Wrap360(f.State.HeadingDeg+min(90, max(-90, f.now.CircleDeg))), true
	}
	return t
}

// circled takes the turn just flown off what is left of the circle.
func (f *Flight) circled(fromDeg float64) {
	if f.now.CircleDeg == 0 {
		return
	}
	left := f.now.CircleDeg - AngleDiff(fromDeg, f.State.HeadingDeg)
	if math.Abs(left) < 1 || math.Signbit(left) != math.Signbit(f.now.CircleDeg) {
		left = 0
	}
	f.now.CircleDeg = left
}

// Speed assigns an indicated airspeed, as a controller does (FAA JO 7110.65 5-7-1);
// zero resumes the aircraft's own.
func (f *Flight) Speed(kts float64) {
	if kts <= 0 {
		f.targets.HasSpeed = false
		return
	}
	f.targets.SpeedKts, f.targets.HasSpeed = kts, true
}

// Direct flies straight to a fix, then on through the legs that follow it.
func (f *Flight) Direct(fix Point, then ...Leg) {
	f.now.HasHeading, f.now.Via, f.now.CircleDeg = false, nil, 0
	f.steerer = NewLeg(Leg{Path: "DF", Fix: fix, HasFix: true}, f.State.Position)
	f.legs = steerers(fix, then)
	f.rejoinAfter(append([]Leg{{Fix: fix, HasFix: true}}, then...))
}

// Fly flies a procedure's legs in turn: a SID, a STAR, a missed approach.
func (f *Flight) Fly(legs []Leg) {
	f.now.HasHeading, f.now.Via, f.now.CircleDeg = false, nil, 0
	f.steerer, f.legs = nil, steerers(f.State.Position, legs)
	f.rejoinAfter(legs)
}

// DescendVia flies an arrival's legs and the altitudes published on them (FAA
// JO 7110.65 4-5-7 h): down at once to the next fix's ceiling, never below a
// floor before it, never climbing, and holding the last altitude reached when
// the legs end.
//
// Never climbing starts with the clearance: it replaces a level the aircraft
// was still climbing to. Where nothing ahead publishes a ceiling, or no legs
// were found, the aircraft holds the altitude it was at.
func (f *Flight) DescendVia(legs []Leg) {
	if f.now.Cleared <= 0 || f.now.Cleared > f.State.AltitudeFt {
		f.now.Cleared = f.State.AltitudeFt
		if f.Phase == PhaseAirborne {
			f.targets.AltitudeFt, f.targets.HasAltitude = f.now.Cleared, true
		}
	}
	if len(legs) == 0 {
		return
	}
	f.now.Via = append([]Leg(nil), f.FlyArrival(legs)...)
}

// viaAltitude is the altitude a descend via is flying to now, from the legs
// still ahead; false when no descend via is being flown.
func (f *Flight) viaAltitude() (float64, bool) {
	remaining := len(f.legs)
	if f.steerer != nil {
		remaining++
	}
	if len(f.now.Via) == 0 || remaining > len(f.now.Via) {
		return 0, false
	}
	ahead := f.now.Via[len(f.now.Via)-remaining:]
	floor, ceiling := 0.0, 0.0
	for _, leg := range ahead {
		if leg.AltitudeFt <= 0 {
			continue
		}
		switch leg.AltitudeRule {
		case "+":
			floor = max(floor, leg.AltitudeFt)
		case "@":
			floor, ceiling = max(floor, leg.AltitudeFt), leg.AltitudeFt
		case "-", "B":
			ceiling = leg.AltitudeFt
		}
		if ceiling > 0 {
			break
		}
	}
	target := f.now.Cleared
	if ceiling > 0 {
		target = max(ceiling, floor)
	}
	return min(target, f.now.Cleared), true
}

// rejoinAfter lets go of the filed route up to the last of its points these
// legs fly through, so the aircraft's own navigation picks up after them. A
// filed route carries its departure and arrival procedures' fixes, and the
// aircraft would otherwise turn back for the first of them when the procedure
// ended.
func (f *Flight) rejoinAfter(legs []Leg) {
	last := -1
	for i, point := range f.now.Route {
		for _, leg := range legs {
			if leg.HasFix && DistanceNM(point, leg.Fix) < RouteCaptureNM {
				last = i
				break
			}
		}
	}
	if last >= 0 {
		f.now.RouteFrom, f.now.Route = f.now.Route[last], f.now.Route[last+1:]
	}
}

// steerers is the legs as they are flown, one steerer each, begun at from. An IF
// after an intercept is not flown to: the aircraft joins the track that leaves
// it, which may be past the fix.
func steerers(from Point, legs []Leg) []Steerer {
	out := make([]Steerer, 0, len(legs))
	for i, leg := range legs {
		_, _, joined := courseOf(legs[i:])
		switch {
		case intercepts(leg):
			out = append(out, newIntercept(leg, legs[i+1:]))
		case leg.Path == "IF" && i > 0 && intercepts(legs[i-1]) && joined:
			out = append(out, &doneLeg{})
		default:
			out = append(out, NewLeg(leg, from))
		}
		if leg.HasFix {
			from = leg.Fix
		}
	}
	return out
}

// Approach flies the final to a runway and lands on it.
func (f *Flight) Approach(runway Runway) {
	f.now.Runway, f.now.HasHeading, f.now.Via, f.now.CircleDeg = runway, false, nil, 0
	f.final = NewFinal(Final{Threshold: runway.Threshold, CourseDeg: runway.CourseDeg, ElevationFt: runway.ElevationFt})
	f.steerer, f.legs, f.Phase, f.now.LandingCleared, f.now.Missed = f.final, nil, PhaseFinal, false, nil
	f.exitPlan, f.planned, f.weighed = nil, false, false
	f.now.UnableApproach = false
	// The clearance cancels any speed assigned before it (FAA JO 7110.65
	// 5-7-1): the aircraft flies its own down the final (finalSpeed) unless a
	// speed is assigned with or after it.
	f.targets.SpeedKts, f.targets.HasSpeed = 0, false
}

// GoAround climbs away: on the published missed approach of the instrument
// approach it was flying, to the highest altitude that publishes, or on the
// runway heading off a visual or where none is published.
func (f *Flight) GoAround() {
	if f.Phase != PhaseFinal {
		return
	}
	f.final, f.steerer, f.Phase, f.now.CircleDeg = nil, nil, PhaseAirborne, 0
	f.now.Cleared = f.now.Runway.ElevationFt + GoAroundFt
	if missed := f.now.Missed; len(missed) > 0 {
		f.now.Missed = nil
		f.Fly(missed)
		highest := 0.0
		for _, leg := range missed {
			highest = max(highest, leg.AltitudeFt)
		}
		if highest > f.now.Runway.ElevationFt {
			f.now.Cleared = highest
		}
	} else {
		f.now.HeadingDeg, f.now.HasHeading, f.now.HeadingTurn = f.now.Runway.CourseDeg, true, contract.TurnEither
	}
	f.targets = Targets{AltitudeFt: f.now.Cleared, HasAltitude: true, SpeedKts: f.Perf.ClimbKts, HasSpeed: true}
}

// Advance is the flight dt seconds later: where it is, and how it looks.
func (f *Flight) Advance(dt float64) {
	if dt <= 0 {
		return
	}
	if !f.now.Dressed {
		f.settle()
	}
	f.advance(dt)
	f.dress(dt)
}

func (f *Flight) advance(dt float64) {
	switch f.Phase {
	case PhaseParked, PhaseStopped, PhaseLinedUp:
		f.State = Step(f.State, Targets{SpeedKts: 0, HasSpeed: true}, f.Perf, dt)
	case PhasePushback:
		if f.now.Paused {
			f.State.GroundspeedKts = 0
			return
		}
		f.State = f.push.Advance(f.State, dt)
		if f.push.Done() {
			f.push, f.Phase = nil, PhaseStopped
		}
	case PhaseTaxiing:
		f.slowBehind()
		steer := f.taxi.Steer(f.State)
		// Told to hold on a runway it is crossing, it goes on off it.
		if f.now.Paused && (f.now.LiningUp || !f.taxi.leaving(f.State.Position)) {
			steer.Stop, steer.Done = true, false
		}
		f.countPileUp(dt)
		f.countFacing(dt)
		blocked := !steer.Stop && !steer.Done && (f.closingOn() || f.givingWay())
		if blocked && f.State.GroundspeedKts == 0 {
			f.taxi.now.TrafficStopSeconds += dt
		} else {
			f.taxi.now.TrafficStopSeconds = 0
		}
		if blocked {
			steer.Stop = true
		}
		f.State = Step(f.State, Steering(Targets{}, steer), f.Perf, dt)
		if steer.Done {
			f.Phase = PhaseStopped
			f.now.AtStand = f.now.ToStand
			if f.now.LiningUp {
				f.Phase, f.now.LiningUp = PhaseLinedUp, false
				if f.now.Rolling {
					f.TakeOff(f.now.Runway, f.now.Cleared)
				}
			}
		}
	case PhaseTakeoff:
		// Down the centreline, steered as the rollout is, so a roll begun a
		// little off it comes back onto it gradually.
		targets := f.targets
		if !targets.HasSpeed {
			targets.SpeedKts, targets.HasSpeed = f.Perf.ClimbKts, true
		} else {
			targets.SpeedKts = f.assignedKts()
		}
		targets.TrackDeg = Centreline(f.now.Runway.Threshold, Destination(f.now.Runway.Threshold, f.now.Runway.CourseDeg, 1),
			f.State.Position, RolloutPerNM, RolloutCutDeg)
		f.State = Step(f.State, targets, f.Perf, dt)
		if f.State.GroundspeedKts >= f.Perf.RotateKts {
			f.State.OnGround, f.Phase = false, PhaseAirborne
			if f.now.Cleared <= 0 {
				// Off the ground with no level and no SID to climb via: climb
				// to a default level rather than fly on at the runway's
				// elevation.
				f.now.Cleared = f.now.Runway.ElevationFt + NoLevelClimbFt
			}
			f.targets.AltitudeFt, f.targets.HasAltitude = f.now.Cleared, f.now.Cleared > 0
		}
	case PhaseAirborne:
		f.beginTurn()
		targets := f.airborneTargets()
		if ft, ok := f.viaAltitude(); ok {
			// The level the arrival allows here is the level the aircraft is
			// cleared to, so it holds it when the legs run out.
			f.now.Cleared, f.targets.AltitudeFt, f.targets.HasAltitude = ft, ft, true
			targets.AltitudeFt, targets.HasAltitude = ft, true
		}
		from := f.State.HeadingDeg
		f.State = Step(f.State, f.circle(targets), f.Perf, dt)
		f.circled(from)
	case PhaseFinal:
		targets, meeting := f.meetingFinal()
		if !meeting {
			steer := f.final.Steer(f.State)
			targets = Steering(f.final.downTo(f.now.Cleared, f.final.Glide(f.State), f.State), steer)
		}
		toGo := DistanceNM(f.State.Position, f.now.Runway.Threshold)
		if len(f.final.now.Floors) > 0 {
			// By the miles still to fly: a path that turns passes the field.
			toGo = f.final.toGoNM(f.State.Position)
		}
		if f.targets.HasSpeed && toGo <= AssignedSpeedEndsNM {
			// Five miles out the assigned speed is over, and the aircraft
			// slows to land.
			f.targets.SpeedKts, f.targets.HasSpeed = 0, false
		}
		targets.SpeedKts, targets.HasSpeed = finalSpeed(f.Perf, toGo, f.State.GroundspeedKts), true
		if len(f.final.now.Floors) > 0 && toGo > scheduleFromNM {
			targets.SpeedKts = f.State.GroundspeedKts
			if f.State.AltitudeFt < SpeedLimitFt {
				targets.SpeedKts = min(targets.SpeedKts, SpeedLimitKts)
			}
		}
		if f.targets.HasSpeed {
			targets.SpeedKts = f.assignedKts()
		}
		from := f.State.HeadingDeg
		f.State = Step(f.State, targets, f.Perf, dt)
		f.circled(from)
		if !f.now.LandingCleared && f.State.AltitudeFt <= f.now.Runway.ElevationFt+LandingDecisionFt {
			// Nobody cleared it to land: it does not.
			f.GoAround()
			return
		}
		if f.State.AltitudeFt <= f.now.Runway.ElevationFt+TouchdownFt {
			f.State.AltitudeFt, f.State.VerticalSpeedFPM, f.State.OnGround = f.now.Runway.ElevationFt, 0, true
			f.State.TurnRateDegPerSec = 0
			f.Phase, f.now.Landed = PhaseRollout, true
		}
	case PhaseRollout:
		f.rollout(dt)
	}
}

// ownSpeedKts is the speed the aircraft flies with none assigned: its climb speed
// while climbing below ten thousand feet, and otherwise what its airspeed is over the
// ground at its altitude, up to its cruise. One going down through ten thousand feet
// slows for the limit first, so that it is there at it.
func (f *Flight) ownSpeedKts() float64 {
	altitude, assigned := f.State.AltitudeFt, f.targets.AltitudeFt
	if altitude < SpeedLimitFt && f.targets.HasAltitude && assigned > altitude {
		return f.Perf.ClimbKts
	}
	airspeed := EnRouteIASKts
	if held := f.now.AirspeedKts; held > 0 {
		airspeed = min(airspeed, held)
	}
	own := min(f.Perf.CruiseKts, trueKts(airspeed, altitude))
	if f.targets.HasAltitude && assigned < SpeedLimitFt && own > SpeedLimitKts {
		slowing := max(0, f.State.GroundspeedKts-SpeedLimitKts) / AirDecelKtsPerSec
		if altitude-SpeedLimitFt <= slowing/60*f.Perf.DescentFPM {
			return SpeedLimitKts
		}
	}
	return own
}

// KeepAirspeed has an aircraft taken over fly the airspeed it has, with no speed
// assigned: the same groundspeed at its level, and less of it further down.
func (f *Flight) KeepAirspeed() {
	f.now.AirspeedKts = f.State.IndicatedKts()
	f.targets.SpeedKts, f.targets.HasSpeed = 0, false
}

// trueKts is an indicated airspeed as the speed through the air at an altitude, by
// the density of the standard atmosphere. With no wind it is the groundspeed.
func trueKts(indicatedKts, altitudeFt float64) float64 {
	return indicatedKts / math.Pow(1-6.8756e-6*clamp(altitudeFt, 0, 36000), 2.128)
}

// assignedKts is the airspeed assigned as the speed over the ground here: under the
// limit below ten thousand feet, and never faster than the aircraft cruises.
func (f *Flight) assignedKts() float64 {
	airspeed := f.targets.SpeedKts
	if f.State.AltitudeFt < SpeedLimitFt {
		airspeed = min(airspeed, SpeedLimitKts)
	}
	return min(trueKts(airspeed, f.State.AltitudeFt), max(f.Perf.CruiseKts, f.targets.SpeedKts))
}

// IndicatedKts is the airspeed the aircraft shows.
func (s *State) IndicatedKts() float64 { return s.GroundspeedKts / trueKts(1, s.AltitudeFt) }

// airborneTargets is what the aircraft steers by in the air: straight out
// until it is high enough to turn, then the heading assigned, the steerer or
// the next leg; and its speed, under the limit below ten thousand feet.
func (f *Flight) airborneTargets() Targets {
	t := f.targets
	if t.HasSpeed {
		t.SpeedKts = f.assignedKts()
	} else {
		t.SpeedKts, t.HasSpeed = f.ownSpeedKts(), true
		if f.State.AltitudeFt < SpeedLimitFt {
			t.SpeedKts = min(t.SpeedKts, SpeedLimitKts)
		}
	}
	if f.now.Runway.Ident != "" && f.State.AltitudeFt < f.now.Runway.ElevationFt+TurnAfterTakeoffFt && f.steerer == nil && !f.now.HasHeading {
		t.TrackDeg, t.HasTrack = f.now.Runway.CourseDeg, true
		return t
	}
	if f.now.HasHeading {
		t.TrackDeg, t.HasTrack = f.now.HeadingDeg, true
		return t
	}
	for f.steerer == nil && len(f.legs) > 0 {
		f.steerer, f.legs = f.legs[0], f.legs[1:]
	}
	if f.steerer == nil {
		// Its own navigation: along the filed route, on toward the
		// destination, or straight on.
		t.TrackDeg, t.HasTrack = f.State.HeadingDeg, true
		if to, ok := f.ownNavigation(); ok {
			t.TrackDeg = BearingDeg(f.State.Position, to)
		}
		return t
	}
	steer := f.steerer.Steer(f.State)
	if steer.Done {
		ended := f.steerer
		f.steerer = nil
		if len(f.legs) > 0 {
			f.steerer, f.legs = f.legs[0], f.legs[1:]
			steer = f.steerer.Steer(f.State)
		} else if endsOnCourse(ended) {
			// A procedure that ends climbing on a course ends in vectors:
			// it flies that heading until it is given one.
			f.now.HeadingDeg, f.now.HasHeading = f.State.HeadingDeg, true
			steer.TrackDeg = f.State.HeadingDeg
		} else {
			// At its last fix it navigates on its own again: the filed route
			// from there, then the destination. Holding the heading it arrived
			// on would fly it away from both.
			t.TrackDeg, t.HasTrack = f.State.HeadingDeg, true
			if to, ok := f.ownNavigation(); ok {
				t.TrackDeg = BearingDeg(f.State.Position, to)
			}
			return t
		}
	}
	return Steering(t, steer)
}
