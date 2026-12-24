package motion

import "math"

// An approach whose final does not run down the runway.
//
// Cleared for any instrument approach, an aircraft flew the runway's extended
// centreline. At most fields the two are one line. At Washington National the
// LDA and the RNAVs to 19 come down the river forty degrees off it, and the
// arrivals cleared for them flew over the city instead, beside the line the
// controller had vectored them to and spaced them on (Approach A86). So an
// offset final is flown by way of the approach's own fixes: along each leg to
// the next, down a path that meets the runway by the distance still to fly,
// and onto the centreline after the last.

const (
	// offsetFinalDeg is how far off the runway a final segment has to be to be
	// flown by its fixes, and offsetFinalMostDeg the most that still leads in.
	offsetFinalDeg     = 2.0
	offsetFinalMostDeg = 90.0
	// offsetLegLeastNM is the shortest leg a course is taken from, and
	// atThresholdNM how near the threshold a fix is the runway itself.
	offsetLegLeastNM = 0.5
	atThresholdNM    = 0.3
	// bendLeadNM is how far before a fix the aircraft turns for the next leg.
	bendLeadNM = 0.3
)

// offsetVia is the fixes an offset final is flown by, from where its first
// straight leg begins; nil for a final down the runway, which needs none.
func offsetVia(runway Runway, legs []Leg) []Point {
	var fixes []Point
	var straight []bool
	for _, leg := range legs {
		if !leg.HasFix || DistanceNM(leg.Fix, runway.Threshold) < atThresholdNM {
			continue
		}
		fixes = append(fixes, leg.Fix)
		straight = append(straight, leg.Path == "TF" || leg.Path == "CF")
	}
	for i := 1; i < len(fixes); i++ {
		if !straight[i] || DistanceNM(fixes[i-1], fixes[i]) < offsetLegLeastNM {
			continue
		}
		off := math.Abs(AngleDiff(BearingDeg(fixes[i-1], fixes[i]), runway.CourseDeg))
		if off <= offsetFinalDeg || off > offsetFinalMostDeg {
			return nil
		}
		return fixes[i-1:]
	}
	return nil
}

// Via is the approach flown by an offset final's fixes.
func (a *FinalApproach) Via(fixes []Point) {
	if len(fixes) >= 2 {
		a.now.Via, a.now.Leg = append([]Point(nil), fixes...), 1
	}
}

// offset reports an aircraft still on the offset part of its final.
func (a *FinalApproach) offset() bool { return a.now.Leg > 0 && a.now.Leg < len(a.now.Via) }

// steerOffset is the track along the offset part, turning for the next leg as
// each fix is reached.
func (a *FinalApproach) steerOffset(position Point) (float64, bool) {
	for a.offset() && DistanceNM(a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg])-AlongTrackNM(a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg], position) <= bendLeadNM {
		a.now.Leg++
	}
	if !a.offset() {
		return 0, false
	}
	return Centreline(a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg], position, LocalizerPerNM, MaxInterceptDeg), true
}

// toGoNM is the distance still to fly to the threshold along the final.
func (a *FinalApproach) toGoNM(position Point) float64 {
	if !a.offset() {
		return max(DistanceNM(a.now.Start, a.now.Final.Threshold)-AlongTrackNM(a.now.Start, a.now.Final.Threshold, position), 0)
	}
	from, to := a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg]
	toGo := DistanceNM(from, to) - AlongTrackNM(from, to, position)
	for i := a.now.Leg + 1; i < len(a.now.Via); i++ {
		toGo += DistanceNM(a.now.Via[i-1], a.now.Via[i])
	}
	return max(toGo+DistanceNM(a.now.Via[len(a.now.Via)-1], a.now.Final.Threshold), 0)
}

// joinOf is where an aircraft that cannot turn straight onto the final flies to
// first, and whether the aircraft at position is one: judged from the
// threshold down the runway's final, and from the first bend down an offset
// one.
func (a *FinalApproach) joinOf(position Point) (Point, bool) {
	from, course := a.now.Final.Threshold, a.now.Final.CourseDeg
	join := Destination(from, course+180, JoinNM)
	if a.offset() {
		from, course = a.now.Via[a.now.Leg], BearingDeg(a.now.Via[a.now.Leg-1], a.now.Via[a.now.Leg])
		join = a.now.Via[a.now.Leg-1]
	}
	return join, math.Abs(AngleDiff(BearingDeg(from, position), course+180)) > JoinConeDeg
}
