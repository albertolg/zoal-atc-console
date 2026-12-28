package motion

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A final met on a heading.
//
// An approach clearance that turns the aircraft gives the heading to meet the
// final on. The aircraft turns to it the way told and holds it until it is time to
// turn onto the final. A heading that will not meet the final ends as soon as that
// can be seen, and the aircraft joins as it does with no heading.

const (
	// meetLeastNM is the nearest the threshold a heading may meet a final down the
	// runway: inside it there is no room left to settle on the final and the path.
	meetLeastNM = 5.0
	// meetMostNM is the furthest out a heading may meet it. Longer finals than this
	// are not flown, and a heading that leads there is going the wrong way.
	meetMostNM = 40.0
	// onFinalNM and onFinalDeg are how near the final, and its course, an aircraft
	// is already flying it.
	onFinalNM  = 0.1
	onFinalDeg = 30.0
	// turnOnMostDeg is the furthest off the final an aircraft still turning to its
	// heading can be to carry the same turn on round to the final.
	turnOnMostDeg = 90.0
)

// firstLine is the course the final is met on: the runway's, or an offset final's
// first leg. leastNM is the nearest its end it may be met.
func (a *FinalApproach) firstLine() (from, to Point, leastNM float64) {
	if a.offset() {
		return a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg], 0
	}
	return a.now.Start, a.now.Final.Threshold, meetLeastNM
}

// headingEnds is whether the heading to the final has been flown far enough: on, at
// the point to turn onto the final, and ends alone where it will not meet it.
// circleDeg is what is left of a turn told left or right.
func (a *FinalApproach) headingEnds(s State, headingDeg, circleDeg float64) (on, ends bool) {
	from, to, leastNM := a.firstLine()
	course, off := BearingDeg(from, to), CrossTrackNM(from, to, s.Position)
	toEnd := DistanceNM(from, to) - AlongTrackNM(from, to, s.Position)
	there := func(nm float64) bool { return nm >= leastNM && nm <= meetMostNM }
	flying := circleDeg == 0 && established(s, headingDeg)

	turn := AngleDiff(s.HeadingDeg, course)
	if there(toEnd) {
		if math.Abs(off) <= onFinalNM && math.Abs(turn) <= onFinalDeg {
			return true, true
		}
		closing := off*math.Sin(rad(turn)) > 0
		sameWay := circleDeg == 0 || math.Signbit(circleDeg) == math.Signbit(turn)
		radius := s.GroundspeedKts / 3600 / rad(AirTurnRateDegPerSec(s.GroundspeedKts))
		if closing && sameWay && (flying || math.Abs(turn) <= turnOnMostDeg) &&
			math.Abs(off) <= radius*(1-math.Cos(rad(turn))) {
			return true, true
		}
	}
	if !flying {
		return false, false
	}
	angle := rad(AngleDiff(course, headingDeg))
	if off*math.Sin(angle) >= 0 {
		// Across it, beside it or going away from it.
		return false, true
	}
	return false, !there(toEnd - math.Abs(off/math.Tan(angle))*math.Copysign(1, math.Cos(angle)))
}

// MeetFinal has the approach just given flown on a heading until it meets the
// final, turned to the way told.
func (f *Flight) MeetFinal(deg float64, way contract.TurnDirection) {
	if f.Phase != PhaseFinal || f.State.OnGround {
		return
	}
	f.now.HeadingDeg, f.now.HasHeading, f.now.HeadingTurn, f.now.CircleDeg = Wrap360(deg), true, way, 0
	f.final.now.OnHeading = true
}

// meetingFinal is the targets while the heading is flown: the level assigned, as
// the clearance says to keep until established. False once it is over.
func (f *Flight) meetingFinal() (Targets, bool) {
	if !f.final.now.OnHeading {
		return Targets{}, false
	}
	f.beginTurn()
	on, ends := f.final.headingEnds(f.State, f.now.HeadingDeg, f.now.CircleDeg)
	if ends || !f.now.HasHeading {
		f.final.now.OnHeading, f.now.HasHeading, f.now.CircleDeg = false, false, 0
		if on {
			f.final.now.Decided, f.final.now.Joining = true, false
		}
		return Targets{}, false
	}
	level := f.now.Cleared
	if level <= 0 {
		level = f.State.AltitudeFt
	}
	return f.circle(Targets{TrackDeg: f.now.HeadingDeg, HasTrack: true, AltitudeFt: level, HasAltitude: true}), true
}
