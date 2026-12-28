package motion

import "math"

// A leg flown on a heading or course until it is a published distance from a
// navaid, or on a published radial of it.

// Which side of its distance a distanceLeg began on.
const (
	inside  = 1
	outside = -1
)

// distanceLeg flies a constant course until it crosses a distance from a navaid,
// outbound where it began nearer than that and inbound where it began further. It
// is done as well when it began further out and the course does not come that
// near: it is past the distance already.
//
// The distance is over the ground. A cockpit's DME reads the slant, a tenth of a
// mile more at 3,000 feet and four miles.
type distanceLeg struct {
	course   float64
	navaid   Point
	distance float64
	// side is where it began: inside or outside, 0 before its first step.
	side int
}

func (d *distanceLeg) Steer(s State) Steer {
	steer := Steer{TrackDeg: d.course}
	away := DistanceNM(s.Position, d.navaid)
	if d.side == 0 {
		d.side = outside
		if away < d.distance {
			d.side = inside
		}
	}
	if d.side == inside {
		steer.Done = away >= d.distance
		return steer
	}
	if away <= d.distance {
		steer.Done = true
		return steer
	}
	if established(s, d.course) {
		ahead := Destination(s.Position, d.course, 1)
		steer.Done = AlongTrackNM(s.Position, ahead, d.navaid) <= 0 ||
			math.Abs(CrossTrackNM(s.Position, ahead, d.navaid)) >= d.distance
	}
	return steer
}

// radialLeg flies a constant course until it crosses a radial of a navaid: the
// line out from it on one bearing, not the one behind it. It is done as well when
// the course does not cross that radial ahead, within RadialNM.
type radialLeg struct {
	course float64
	navaid Point
	radial float64
}

// RadialNM is how far out from its navaid a radial is looked for.
const RadialNM = 100.0

func (r *radialLeg) Steer(s State) Steer {
	steer := Steer{TrackDeg: r.course}
	if !established(s, r.course) {
		return steer
	}
	out := Destination(r.navaid, r.radial, RadialNM)
	off := CrossTrackNM(r.navaid, out, s.Position)
	angle := rad(AngleDiff(r.radial, r.course))
	if off*math.Sin(angle) >= 0 {
		// On it, across it or not closing on it.
		steer.Done = true
		return steer
	}
	meets := AlongTrackNM(r.navaid, out, s.Position) + math.Abs(off/math.Sin(angle))*math.Cos(angle)
	steer.Done = meets < 0 || meets > RadialNM
	return steer
}

// established is whether an aircraft has turned onto a heading it is to fly.
func established(s State, heading float64) bool {
	return math.Abs(AngleDiff(s.HeadingDeg, heading)) <= OnHeadingDeg
}
