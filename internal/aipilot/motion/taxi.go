package motion

import (
	"math"
	"slices"
)

// Taxi speeds and distances.
const (
	// TaxiKts is a taxi on a straight.
	TaxiKts = 15.0
	// TaxiBendKts and the speeds after it are for corners, taken slower the
	// sharper they are: TaxiBendKts through a bend up to TaxiBendDeg,
	// TaxiTurnKts through a turn up to TaxiTurnDeg, and TaxiSharpTurnKts
	// through anything sharper. A turn of TurnAheadDeg or less is taken at
	// TaxiKts.
	TaxiBendKts      = 12.0
	TaxiTurnKts      = 8.0
	TaxiSharpTurnKts = 5.0
	TurnAheadDeg     = 30.0
	TaxiBendDeg      = 60.0
	TaxiTurnDeg      = 100.0
	// TurnMarginM is how far before a turn's start the aircraft is already
	// down to the turn's speed.
	TurnMarginM = 5.0
	// AlignedDeg is how close to the new taxiway's track the heading has to
	// be before the aircraft speeds up out of a turn.
	AlignedDeg = 10.0
	// TaxiLookaheadM is how far ahead along the taxiway the aircraft aims
	// when it is off the centreline: off by that much, it cuts back at 45°.
	TaxiLookaheadM = 20.0
	// PointReachedM is how close to the route's last point the aircraft's nose
	// gear has reached it (nose.go). A corner is passed where its turn begins
	// instead.
	PointReachedM = 15.0
	// HoldShortStopM is how close to a hold-short point the nose gear stops.
	HoldShortStopM = 20.0
)

// Taxi follows a taxi route over the diagram and stops at each hold short until
// released (contract ElementTaxi's Route and HoldShort, resolved to points).
//
// It holds the centreline of each leg rather than aiming at the next point. It
// slows to a corner's speed before the corner, begins the turn where an arc at
// that speed meets the next taxiway tangentially (R·tan(θ/2) before the point),
// and speeds up again only once lined up with the new taxiway. Turning at the
// point itself, or speeding up mid-turn, would swing a sharp corner wide of the
// pavement.
type Taxi struct {
	// now is the route and how far along it the aircraft is.
	now TaxiSnapshot
}

// NewTaxi is a taxi along route that stops at each point of holdShort, in
// order, until released. The first leg starts where the aircraft is when it
// is first steered.
func NewTaxi(route, holdShort []Point) *Taxi {
	return &Taxi{now: TaxiSnapshot{Route: route, Holds: holdShort}}
}

// CornerKts is the speed a corner of turnDeg (either way) is taken at.
func CornerKts(turnDeg float64) float64 {
	turn := math.Abs(turnDeg)
	switch {
	case turn <= TurnAheadDeg:
		return TaxiKts
	case turn <= TaxiBendDeg:
		return TaxiBendKts
	case turn <= TaxiTurnDeg:
		return TaxiTurnKts
	default:
		return TaxiSharpTurnKts
	}
}

// TurnLeadM is how far before a corner of turnDeg the turn begins at kts:
// R·tan(θ/2), R the ground turn radius at that speed, so the arc ends on the
// next taxiway's centreline; and half the distance the nose takes to reach
// its rate (GroundTurnAccelDegPerSec2) earlier, because a turn eased into
// lags an arc turned at once by that much, and so does its easing out.
func TurnLeadM(turnDeg, kts float64) float64 {
	turn := math.Min(math.Abs(turnDeg), 170)
	ease := GroundTurnRateDegPerSec(kts) / GroundTurnAccelDegPerSec2 * kts * mpsPerKt / 2
	return GroundTurnRadiusM(kts)*math.Tan(rad(turn)/2) + ease
}

// Steer is the taxi now.
func (t *Taxi) Steer(s State) Steer {
	if !t.now.Started {
		t.now.From, t.now.Started = s.Position, true
		t.join(s)
	}
	for t.now.Next < len(t.now.Route) && t.passed(s) {
		if t.now.Next+1 < len(t.now.Route) {
			if turn := t.corner(); math.Abs(turn) > TurnAheadDeg {
				t.now.Turning, t.now.TurnKts, t.now.ExitKts = true, CornerKts(turn), 0
			}
		}
		t.now.From = t.now.Route[t.now.Next]
		t.now.Next++
	}
	if t.now.Next == len(t.now.Route) {
		return Steer{TrackDeg: s.HeadingDeg, Stop: true, Done: true}
	}

	track := t.track(s.Position)
	if t.now.Hold < len(t.now.Holds) && (DistanceNM(noseGear(s, t.now.NoseM), t.now.Holds[t.now.Hold])*MetresPerNM <= HoldShortStopM ||
		t.stillShortOf(s, t.now.Hold, t.now.Next)) {
		t.now.Holding = true
		return Steer{TrackDeg: track, Stop: true}
	}
	t.now.Holding = false

	if t.now.ExitKts > 0 && t.leftM(s.Position) <= brakingM(s.GroundspeedKts, TaxiKts)+TurnMarginM {
		t.now.ExitKts = 0
	}
	speed := t.straightKts()
	if t.now.Turning {
		if math.Abs(AngleDiff(s.HeadingDeg, BearingDeg(t.now.From, t.now.Route[t.now.Next]))) <= AlignedDeg {
			t.now.Turning = false
		} else {
			speed = t.now.TurnKts
		}
	}
	if t.now.Next+1 < len(t.now.Route) {
		turn := t.corner()
		if corner := t.cornerKts(turn); corner < speed &&
			t.toGoM(s.Position) <= brakingM(s.GroundspeedKts, corner)+t.leadM(turn)+TurnMarginM {
			speed = corner
		}
	}
	return Steer{TrackDeg: track, SpeedKts: speed}
}

// passed is whether the point being taxied to is done with: reached, gone
// past abeam, or, at a corner, where the turn onto the next leg begins.
func (t *Taxi) passed(s State) bool {
	target := t.now.Route[t.now.Next]
	togo := t.toGoM(s.Position)
	if togo < 0 {
		return true
	}
	if t.now.Next+1 < len(t.now.Route) && DistanceNM(t.now.From, target)*MetresPerNM >= 1 {
		return togo <= t.leadM(t.corner())
	}
	return DistanceNM(noseGear(s, t.now.NoseM), target)*MetresPerNM <= PointReachedM
}

// corner is the turn at the point being taxied to, onto the leg after it.
func (t *Taxi) corner() float64 {
	at := t.now.Route[t.now.Next]
	return AngleDiff(BearingDeg(t.now.From, at), BearingDeg(at, t.now.Route[t.now.Next+1]))
}

// leadM is where before the point being taxied to the turn there begins,
// never further back than the leg it ends or than half the leg after it.
func (t *Taxi) leadM(turn float64) float64 {
	at := t.now.Route[t.now.Next]
	in := DistanceNM(t.now.From, at) * MetresPerNM
	out := DistanceNM(at, t.now.Route[t.now.Next+1]) * MetresPerNM
	return math.Min(TurnLeadM(turn, t.cornerKts(turn)), math.Min(in, out/2))
}

// straightKts is the speed along a straight: a taxi's, or the one a high-speed exit
// was taken at.
func (t *Taxi) straightKts() float64 { return math.Max(TaxiKts, t.now.ExitKts) }

// cornerKts is CornerKts, with a bend that a taxi does not slow for taken at the
// speed of the straight.
func (t *Taxi) cornerKts(turnDeg float64) float64 {
	if math.Abs(turnDeg) <= TurnAheadDeg {
		return t.straightKts()
	}
	return CornerKts(turnDeg)
}

// brakingM is how far a taxiing aircraft rolls while it slows from one speed to
// another.
func brakingM(fromKts, toKts float64) float64 {
	v, u := fromKts*mpsPerKt, toKts*mpsPerKt
	return math.Max(0, v*v-u*u) / (2 * GroundDecelKtsPerSec * mpsPerKt)
}

// leftM is how far the aircraft still has to taxi to the end of the route.
func (t *Taxi) leftM(p Point) float64 {
	left := t.toGoM(p)
	for i := t.now.Next; i+1 < len(t.now.Route); i++ {
		left += DistanceNM(t.now.Route[i], t.now.Route[i+1]) * MetresPerNM
	}
	return left
}

// joinSlackM is how much further than the nearest leg an earlier leg may be
// and still be the one joined, so a route that passes near itself is joined
// where it first comes by rather than where it comes back.
const joinSlackM = 15.0

// joinOnRouteM is how near a leg the aircraft must be to be on the route
// already. Further off, the route is ahead of it and begins at its start.
const joinOnRouteM = 30.0

// join starts the taxi where the aircraft is on the route rather than at its
// first point: from the nearest leg, with the hold shorts behind it already
// passed, except one whose runway is still ahead (stillShortOf). A repeated taxi
// instruction can carry the whole route from the stand again, and starting at the
// first point would turn the aircraft back. An aircraft further than joinOnRouteM
// from the route joins it at its start.
func (t *Taxi) join(s State) {
	p := s.Position
	if len(t.now.Route) < 2 {
		return
	}
	type leg struct {
		offM  float64
		ahead bool // p is behind the leg's start
	}
	legs := make([]leg, len(t.now.Route)-1)
	best := math.Inf(1)
	for i := range legs {
		a, b := t.now.Route[i], t.now.Route[i+1]
		length := DistanceNM(a, b) * MetresPerNM
		along := AlongTrackNM(a, b, p) * MetresPerNM
		var off float64
		switch {
		case length < 1 || along <= 0:
			off = DistanceNM(p, a) * MetresPerNM
			legs[i].ahead = along <= 0
		case along >= length:
			off = DistanceNM(p, b) * MetresPerNM
		default:
			off = math.Abs(CrossTrackNM(a, b, p)) * MetresPerNM
		}
		legs[i].offM = off
		best = math.Min(best, off)
	}
	if best > joinOnRouteM {
		return
	}
	for i, l := range legs {
		if l.offM > best+joinSlackM {
			continue
		}
		if i == 0 && l.ahead {
			return
		}
		t.now.Next, t.now.From = i+1, t.now.Route[i]
		for t.now.Hold < len(t.now.Holds) && t.nearestPoint(t.now.Holds[t.now.Hold]) <= i && !t.stillShortOf(s, t.now.Hold, i+1) {
			t.now.Hold++
		}
		return
	}
}

// nearestPoint is the index of the route point nearest q.
func (t *Taxi) nearestPoint(q Point) int {
	nearest, index := math.Inf(1), 0
	for i, r := range t.now.Route {
		if d := DistanceNM(q, r); d < nearest {
			nearest, index = d, i
		}
	}
	return index
}

// toGoM is how far along the leg the point being taxied to still is.
func (t *Taxi) toGoM(p Point) float64 {
	at := t.now.Route[t.now.Next]
	length := DistanceNM(t.now.From, at) * MetresPerNM
	if length < 1 {
		return DistanceNM(p, at) * MetresPerNM
	}
	return length - AlongTrackNM(t.now.From, at, p)*MetresPerNM
}

// track is the leg's course, cut back toward its centreline when off it.
func (t *Taxi) track(p Point) float64 {
	at := t.now.Route[t.now.Next]
	if DistanceNM(t.now.From, at)*MetresPerNM < 1 {
		return BearingDeg(p, at)
	}
	off := CrossTrackNM(t.now.From, at, p) * MetresPerNM
	return Wrap360(BearingDeg(t.now.From, at) - deg(math.Atan2(off, TaxiLookaheadM)))
}

// Release lets the aircraft past the hold short it is at or coming to. Past the
// last hold it does nothing.
func (t *Taxi) Release() {
	if t.now.Hold < len(t.now.Holds) {
		t.now.Hold++
	}
	t.now.Holding = false
}

// shortOf is whether a hold short on the route is still ahead of the aircraft. One
// stopped at it can already be on the leg after it, turning there.
func (t *Taxi) shortOf(s State, hold Point) bool {
	return slices.Contains(t.now.Route[t.now.Next:], hold) ||
		(DistanceNM(noseGear(s, t.now.NoseM), hold)*MetresPerNM <= HoldShortStopM &&
			math.Abs(AngleDiff(s.HeadingDeg, BearingDeg(s.Position, hold))) < 90)
}

// Remaining is the route still to taxi and the hold shorts not yet released.
func (t *Taxi) Remaining() (route, holds []Point) {
	return append([]Point(nil), t.now.Route[t.now.Next:]...), append([]Point(nil), t.now.Holds[t.now.Hold:]...)
}

// Holding is whether the aircraft is stopped at a hold short.
func (t *Taxi) Holding() bool { return t.now.Holding }

// ahead is the route still to taxi from p, up to m metres of it: p, each
// point not yet reached, and the last leg carried straight on to make up the
// distance, since what stands just past the end of a route is still in the way
// of reaching it.
func (t *Taxi) ahead(p Point, m float64) []Point {
	path := []Point{p}
	left := m
	for i := t.now.Next; i < len(t.now.Route) && left > 0; i++ {
		leg := DistanceNM(path[len(path)-1], t.now.Route[i]) * MetresPerNM
		if leg >= left {
			return append(path, Destination(path[len(path)-1], BearingDeg(path[len(path)-1], t.now.Route[i]), left/MetresPerNM))
		}
		path, left = append(path, t.now.Route[i]), left-leg
	}
	if n := len(path); n >= 2 && left > 0 {
		path = append(path, Destination(path[n-1], BearingDeg(path[n-2], path[n-1]), left/MetresPerNM))
	}
	return path
}
