package motion

import "math"

const (
	// steepestPath is how much steeper than the glide path the aircraft comes down at
	// the most (FinalApproach.descent).
	steepestPath = 1.5
	// besideFinalNM is how near the final an aircraft is that would meet the arrivals
	// on it, flying back out to join.
	besideFinalNM = 2.5
)

// UnableApproach is an approach clearance the crew heard and cannot fly from where the
// aircraft is. It flies on as it was until it is told something else.
func (f *Flight) UnableApproach() bool { return f.now.UnableApproach }

// cannotFly is an approach to a runway, with no turn or fix to begin it, that does not
// lead to a landing from here: too high for the miles left, or with the join behind the
// aircraft, back out along the final it is already beside.
func (f *Flight) cannotFly(runway Runway) bool {
	final := NewFinal(Final{Threshold: runway.Threshold, CourseDeg: runway.CourseDeg, ElevationFt: runway.ElevationFt})
	here := f.State.Position
	miles := DistanceNM(here, runway.Threshold)
	if join, outside := final.joinOf(here); outside {
		along := AlongTrackNM(final.now.Start, runway.Threshold, here) - AlongTrackNM(final.now.Start, runway.Threshold, join)
		if beside := math.Abs(CrossTrackNM(final.now.Start, runway.Threshold, here)); beside < besideFinalNM && along > 0 {
			return true
		}
		miles = DistanceNM(here, join) + JoinNM
	}
	return f.State.AltitudeFt-runway.ElevationFt > steepestPath*miles*FeetPerNM*math.Tan(rad(GlideDeg))
}
