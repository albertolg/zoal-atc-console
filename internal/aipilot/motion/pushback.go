package motion

import "math"

// Pushing back, named so a test and a reader agree.
const (
	// PushKts is a tug pushing an aircraft back.
	PushKts = 3.0
	// PushSwingM is the furthest the tail is pushed past the end of the
	// route, out along the taxiway, while it is swung round to face the way
	// it will taxi.
	PushSwingM = 30.0
	// PushTurnDegPerSec is the rate a tug turns an aircraft at where it has
	// the room: at PushKts, a turn of about fifteen metres' radius. A tighter
	// corner is turned on a tighter arc, never by sliding.
	PushTurnDegPerSec = 6.0
	// pushStepM is how finely the path is drawn.
	pushStepM = 0.5
)

// Push is an aircraft pushed back from a stand: tail first along the way
// from the stand onto the taxiway, swung round onto the taxiway so the nose
// ends facing the way it will taxi, and stopped there.
//
// The aircraft moves the way its tail points, always. A tug turns it by
// steering the nosewheel, so a corner is an arc the aircraft rolls round, and
// the swing is an arc off the lead-in onto the taxiway's line, ending tail
// first along it. Pushed in a straight line while the nose was turned
// separately, an aircraft at San Diego slid sideways at up to 117 degrees to
// the way it was moving, and the cockpit drew a push that lurched.
//
// Without a push at all, an aircraft at a gate given a taxi route that begins
// behind it turned round on the spot to taxi it: a 360 at the gate, through
// whatever was parked beside it (#1068).
type Push struct {
	// now is the path and how far along it the aircraft is.
	now PushSnapshot
}

// NewPush is a push from a stand where the aircraft points headingDeg, along
// route, stand first, ending facing facingDeg true.
func NewPush(route []Point, headingDeg, facingDeg float64) *Push {
	facing := Wrap360(facingDeg)
	return &Push{now: PushSnapshot{Route: pushPath(route, Wrap360(headingDeg+180), Wrap360(facing+180)), FacingDeg: facing}}
}

// Done is whether the push has ended.
func (p *Push) Done() bool { return p.now.Done }

// Advance is the aircraft dt seconds further into the push.
func (p *Push) Advance(s State, dt float64) State {
	if p.now.Done || dt <= 0 {
		return s
	}
	step := PushKts * dt / 3600
	for p.now.Next < len(p.now.Route) {
		target := p.now.Route[p.now.Next]
		d := DistanceNM(s.Position, target)
		if d*MetresPerNM < 0.01 {
			p.now.Next++
			continue
		}
		if d <= step {
			s.Position, step = target, step-d
			p.now.Next++
			continue
		}
		s.Position = Destination(s.Position, BearingDeg(s.Position, target), step)
		break
	}
	if p.now.Next >= len(p.now.Route) {
		p.now.Done = true
		s.HeadingDeg, s.GroundspeedKts, s.Backward, s.TurnRateDegPerSec = p.now.FacingDeg, 0, false, 0
		return s
	}
	before := s.HeadingDeg
	s.HeadingDeg = Wrap360(p.trackAt(s.Position) + 180)
	s.TurnRateDegPerSec = AngleDiff(before, s.HeadingDeg) / dt
	s.GroundspeedKts, s.VerticalSpeedFPM, s.OnGround, s.Backward = PushKts, 0, true, true
	return s
}

// trackAt is the way the aircraft moves at a point on the leg it is on: the
// path's direction at each end of the leg, blended by how far along it the
// point is, so the heading turns smoothly rather than in a step at each point.
func (p *Push) trackAt(at Point) float64 {
	i := max(p.now.Next, 1)
	from, to := p.now.Route[i-1], p.now.Route[i]
	fraction := 0.0
	if length := DistanceNM(from, to); length > 0 {
		fraction = math.Min(1, DistanceNM(from, at)/length)
	}
	start, end := p.direction(i-1), p.direction(i)
	return Wrap360(start + AngleDiff(start, end)*fraction)
}

// direction is the way the path runs at one of its points: the mean of the
// legs either side of it.
func (p *Push) direction(i int) float64 {
	last := len(p.now.Route) - 1
	switch {
	case last < 1:
		return Wrap360(p.now.FacingDeg + 180)
	case i <= 0:
		return BearingDeg(p.now.Route[0], p.now.Route[1])
	case i >= last:
		return BearingDeg(p.now.Route[last-1], p.now.Route[last])
	}
	in, out := BearingDeg(p.now.Route[i-1], p.now.Route[i]), BearingDeg(p.now.Route[i], p.now.Route[i+1])
	return Wrap360(in + AngleDiff(in, out)/2)
}

// pushPath is the path a pushed aircraft rolls along: out of the stand the
// way its tail points (startTrack), swung onto the route, along it with each
// corner turned as an arc, and at the end swung onto the taxiway's line so it
// ends moving along endTrack, the reverse of the way it will taxi.
func pushPath(route []Point, startTrack, endTrack float64) []Point {
	route = distinct(route)
	if len(route) < 2 {
		return route
	}
	origin := route[0]
	xy := func(p Point) vec {
		east, north := origin.OffsetMeters(p)
		return vec{east, north}
	}
	radius := PushKts * 1852 / 3600 / (PushTurnDegPerSec * math.Pi / 180)

	// Out of the stand: rolled tail first and turned toward the first point
	// it is pushed to, until the tail points there.
	position, track := vec{}, startTrack
	path := []vec{position}
	first := xy(route[1])
	for range 1000 {
		ahead := first.sub(position)
		turn := AngleDiff(track, ahead.bearing())
		if math.Abs(turn) < 0.5 || ahead.length() < 2*pushStepM {
			break
		}
		limit := pushStepM / radius * 180 / math.Pi
		track = Wrap360(track + math.Max(-limit, math.Min(limit, turn)))
		heading := unitAlong(track)
		position = position.add(heading.scale(pushStepM))
		path = append(path, position)
	}

	// Then straight legs with each corner an arc, and one corner more at the
	// end, off the lead-in onto the taxiway's line.
	corners := []vec{position}
	for _, p := range route[1:] {
		corners = append(corners, xy(p))
	}
	end := corners[len(corners)-1]
	heading := unitAlong(endTrack)
	corners = append(corners, end.add(heading.scale(PushSwingM)))
	from := position
	for i := 1; i < len(corners)-1; i++ {
		corner := corners[i]
		in, out := corner.sub(from), corners[i+1].sub(corner)
		swing := i == len(corners)-2
		theta := math.Abs(AngleDiff(in.bearing(), out.bearing())) * math.Pi / 180
		if in.length() < 1e-6 || theta < 0.5*math.Pi/180 {
			path, from = appendLine(path, corner), corner
			if swing {
				break // already moving along the taxiway: nothing to swing
			}
			continue
		}
		room := out.length() / 2
		if swing {
			room = out.length()
		}
		d := math.Min(radius*math.Tan(theta/2), math.Min(in.length(), room))
		unit := in.unit()
		outUnit := out.unit()
		enter, leave := corner.sub(unit.scale(d)), corner.add(outUnit.scale(d))
		path = appendLine(path, enter)
		path = appendArc(path, in.bearing(), out.bearing(), d, theta)
		from = leave
	}
	out := make([]Point, 0, len(path))
	for _, v := range path {
		out = append(out, Destination(origin, v.bearing(), v.length()/MetresPerNM))
	}
	return distinct(out)
}

// appendArc adds the arc from the path's end, moving along inDeg, round to
// outDeg, its tangent points d from the corner, turning theta radians.
func appendArc(path []vec, inDeg, outDeg, d, theta float64) []vec {
	r := d / math.Tan(theta/2)
	sign := 1.0
	if AngleDiff(inDeg, outDeg) < 0 {
		sign = -1
	}
	enter := path[len(path)-1]
	heading := unitAlong(inDeg + sign*90)
	centre := enter.add(heading.scale(r))
	steps := max(1, int(math.Ceil(r*theta/pushStepM)))
	for k := 1; k <= steps; k++ {
		track := inDeg + sign*theta*180/math.Pi*float64(k)/float64(steps)
		heading := unitAlong(track - sign*90)
		path = append(path, centre.add(heading.scale(r)))
	}
	return path
}

// appendLine adds the straight from the path's end to a point.
func appendLine(path []vec, to vec) []vec {
	from := path[len(path)-1]
	way := to.sub(from)
	steps := int(math.Ceil(way.length() / pushStepM))
	for k := 1; k <= steps; k++ {
		path = append(path, from.add(way.scale(float64(k)/float64(steps))))
	}
	return path
}

// distinct drops a point within a centimetre of the one before it.
func distinct(points []Point) []Point {
	var out []Point
	for _, p := range points {
		if len(out) > 0 && DistanceNM(out[len(out)-1], p)*MetresPerNM < 0.01 {
			continue
		}
		out = append(out, p)
	}
	return out
}

// vec is metres east and north of a push's stand.
type vec struct{ east, north float64 }

// unitAlong is the unit vector along a bearing.
func unitAlong(deg float64) vec {
	rad := deg * math.Pi / 180
	return vec{math.Sin(rad), math.Cos(rad)}
}

func (v *vec) add(o vec) vec       { return vec{v.east + o.east, v.north + o.north} }
func (v *vec) sub(o vec) vec       { return vec{v.east - o.east, v.north - o.north} }
func (v *vec) scale(k float64) vec { return vec{v.east * k, v.north * k} }
func (v *vec) length() float64     { return math.Hypot(v.east, v.north) }
func (v *vec) bearing() float64    { return Wrap360(math.Atan2(v.east, v.north) * 180 / math.Pi) }

func (v *vec) unit() vec {
	if l := v.length(); l > 0 {
		return v.scale(1 / l)
	}
	return *v
}
