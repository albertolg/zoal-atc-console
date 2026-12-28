package motion

import "math"

// Meeting the course of the next leg.
const (
	// OnHeadingDeg is how near its heading an aircraft is flying it. While it is
	// still turning there, where it will meet a course is not known yet.
	OnHeadingDeg = 5.0
	// CourseLineNM is how much of a course is looked at: this far back from the
	// fix it leads to, or this far on from the fix it leaves.
	CourseLineNM = 30.0
)

// interceptLeg flies a constant heading until it is time to turn onto the
// course from one point to another. It is done as well when the heading will
// not meet that course before its end: already past it, flying beside it or
// away from it, or too far along. The next leg then cuts back onto its course,
// or finds its fix behind and ends in turn.
type interceptLeg struct {
	course   float64
	from, to Point
}

// intercepts is whether a leg is a heading or course flown to an intercept.
func intercepts(leg Leg) bool { return leg.Path == "VI" || leg.Path == "CI" }

// newIntercept is the steerer of a VI or CI leg, which ends at the course of what
// follows it. Where that is not known there is nothing to meet, and the leg is
// done at once.
func newIntercept(leg Leg, then []Leg) Steerer {
	from, to, known := courseOf(then)
	if leg.CourseDeg == 0 || !known {
		return &doneLeg{}
	}
	return &interceptLeg{course: leg.CourseDeg, from: from, to: to}
}

// courseOf is the course these legs begin on: a CF's to its fix, an FA's,
// FC's, FD's or FM's from its fix, or the track between the first two fixes of a route that
// begins with an IF. False for any other leg, and where no course is published.
func courseOf(legs []Leg) (from, to Point, known bool) {
	if len(legs) == 0 || !legs[0].HasFix {
		return from, to, false
	}
	first := legs[0]
	switch first.Path {
	case "CF":
		return Destination(first.Fix, first.CourseDeg+180, CourseLineNM), first.Fix, first.CourseDeg != 0
	case "FA", "FC", "FD", "FM":
		return first.Fix, Destination(first.Fix, first.CourseDeg, CourseLineNM), first.CourseDeg != 0
	case "IF":
		if len(legs) > 1 && legs[1].Path == "TF" && legs[1].HasFix {
			return first.Fix, legs[1].Fix, true
		}
	}
	return from, to, false
}

func (i *interceptLeg) Steer(s State) Steer {
	steer := Steer{TrackDeg: i.course}
	if !established(s, i.course) {
		return steer
	}
	off := CrossTrackNM(i.from, i.to, s.Position)
	angle := rad(AngleDiff(BearingDeg(i.from, i.to), i.course))
	if off*math.Sin(angle) >= 0 {
		// On it, across it or not closing on it.
		steer.Done = true
		return steer
	}
	meets := AlongTrackNM(i.from, i.to, s.Position) + math.Abs(off/math.Tan(angle))*math.Copysign(1, math.Cos(angle))
	// A turn of this many degrees moves the aircraft this far across the course.
	radius := s.GroundspeedKts / 3600 / rad(AirTurnRateDegPerSec(s.GroundspeedKts))
	steer.Done = meets > DistanceNM(i.from, i.to) || math.Abs(off) <= radius*(1-math.Cos(angle))
	return steer
}
