package motion

import "math"

// The final approach, named so a test and a reader agree.
const (
	// GlideDeg is the glide path.
	GlideDeg = 3.0
	// ThresholdCrossingFt is the height over the threshold the path passes.
	ThresholdCrossingFt = 50.0
	// FeetPerNM is a nautical mile in feet.
	FeetPerNM = 6076.12
	// JoinConeDeg is how far off the final course, seen from the threshold,
	// an aircraft can be and still turn straight onto the final. Anywhere
	// else (abeam, or on the far side of the field) it joins first.
	JoinConeDeg = 30.0
	// JoinNM is how far out on the final an aircraft joins it from outside
	// the cone.
	JoinNM = 8.0
	// LocalizerPerNM is how hard the final corrects back onto the centreline:
	// degrees of cut per mile off it. An en-route leg's InterceptPerNM settles
	// over minutes, which on a final is a landing beside the runway: into
	// Toronto ACA112 was cleared with a mile and a half to make up, was still
	// 100 metres right of 05 over the threshold, and touched down 76 metres
	// off a 61-metre runway. This settles in about ten seconds.
	LocalizerPerNM = 150.0
	// TouchdownFPM is the rate a flare arrives on the runway at. The path is
	// flown to the pavement and Step captures it the way it captures a level,
	// along FlareAccelFPMPerSec's curve.
	TouchdownFPM = 120.0
	// FlareAccelFPMPerSec is how gently the flare takes the sink off: from a
	// three-degree path's 740 fpm at 140 knots it begins about forty feet up
	// and lasts five to six seconds, the nose coming up about two and a half
	// degrees. At the fleet's VerticalAccelFPMPerSec it began eighteen feet
	// up and was over in two seconds, between two traffic samples, and into
	// San Diego SWA3995 landed with nothing on the screen flaring.
	FlareAccelFPMPerSec = 110.0
	// pathConvergeFt is how far off the glide path the descent rate is
	// doubled, above it, or brought to nothing, below it: about a quarter of a
	// minute to close on the path at approach speed.
	pathConvergeFt = 100.0
)

// Final is a runway's final approach: the threshold landed on, the landing
// direction (true) and the field elevation there.
type Final struct {
	Threshold   Point
	CourseDeg   float64
	ElevationFt float64
}

// FinalApproach flies a final: onto the extended centreline and down the
// glide path to the threshold.
type FinalApproach struct {
	// now is the final and how far the aircraft has got with it.
	now FinalSnapshot
}

// NewFinal is the approach to a final. Its course starts 30 NM out:
// start = Destination(Threshold, CourseDeg+180, 30).
func NewFinal(f Final) *FinalApproach {
	start := Destination(f.Threshold, f.CourseDeg+180, 30)
	return &FinalApproach{now: FinalSnapshot{Final: f, Start: start}}
}

// Steer flies the localizer: exactly as a TF leg from start to Threshold
// (track = BearingDeg(start, Threshold) - clamp(CrossTrackNM(start, Threshold,
// position) * InterceptPerNM, -MaxInterceptDeg, +MaxInterceptDeg), wrapped).
// Done once the aircraft is on the ground.
func (a *FinalApproach) Steer(s State) Steer {
	if a.joiningAt(s.Position) {
		if DistanceNM(s.Position, a.now.Join) > FixPassedNM {
			return Steer{TrackDeg: BearingDeg(s.Position, a.now.Join)}
		}
		a.now.Joining = false
	}
	track, offset := a.steerOffset(s.Position)
	if !offset {
		track = Centreline(a.now.Start, a.now.Final.Threshold, s.Position, LocalizerPerNM, MaxInterceptDeg)
	}
	done := s.OnGround
	return Steer{
		TrackDeg: track,
		SpeedKts: 0,
		Done:     done,
	}
}

// Centreline is the track that brings an aircraft at position onto the line
// from `from` through `to` and along it: the line's bearing, cut toward it by
// perNM degrees for every mile off it, never by more than maxDeg.
func Centreline(from, to, position Point, perNM, maxDeg float64) float64 {
	track := BearingDeg(from, to)
	track -= clamp(CrossTrackNM(from, to, position)*perNM, -maxDeg, maxDeg)
	return Wrap360(track)
}

// PathAltitudeFt is where the glide path is at a position: ElevationFt +
// ThresholdCrossingFt + toGoNM * FeetPerNM * tan(GlideDeg).
func (a *FinalApproach) PathAltitudeFt(position Point) float64 {
	return a.now.Final.ElevationFt + ThresholdCrossingFt + a.toGoNM(position)*FeetPerNM*math.Tan(GlideDeg*math.Pi/180)
}

// Glide is the vertical targets on the path at groundspeed gs: AltitudeFt the
// field elevation (the path ends on the runway), HasAltitude, and
// VerticalSpeedFPM the descent the path needs, gs * FeetPerNM / 60 *
// tan(GlideDeg), arriving at TouchdownFPM (the flare). Above the path by more than 200 ft the rate is 1.5 times
// that, to catch it; below it by more than 100 ft it is 0 (hold the altitude
// until the path comes down to meet the aircraft) with AltitudeFt the
// aircraft's own altitude.
//
// Never below an altitude published at a fix still ahead.
func (a *FinalApproach) Glide(s State) Targets {
	return a.heldUp(a.descent(s), s.AltitudeFt)
}

// descent is Glide without the altitudes published on the way.
func (a *FinalApproach) descent(s State) Targets {
	if a.joiningAt(s.Position) {
		// Not on the final yet, so not on its path: down to where the path
		// is at the join, never below it, and no lower than the aircraft is.
		return Targets{AltitudeFt: math.Min(s.AltitudeFt, a.PathAltitudeFt(a.now.Join)), HasAltitude: true}
	}
	on := a.PathAltitudeFt(s.Position)
	rate := s.GroundspeedKts * FeetPerNM / 60 * math.Tan(GlideDeg*math.Pi/180)
	above := s.AltitudeFt - on
	var vs float64
	if above > 200 {
		vs = 1.5 * rate
		s.AltitudeFt = a.now.Final.ElevationFt
	} else if above < -100 {
		vs = 0
		// AltitudeFt remains as is
	} else {
		// On the path, its own rate; off it, steeper or shallower until it
		// is met. Given the path's rate anywhere in the band, an aircraft a
		// hundred feet under it flew down parallel to it: into Burbank
		// SWA2304 touched down 160 metres before runway 08 began.
		vs = rate * clamp(1+above/pathConvergeFt, 0.25, 1.5)
		s.AltitudeFt = a.now.Final.ElevationFt
	}
	t := Targets{AltitudeFt: s.AltitudeFt, HasAltitude: true, VerticalSpeedFPM: vs}
	if s.AltitudeFt == a.now.Final.ElevationFt {
		// Down to the runway, arriving at the touchdown rate: the flare.
		t.ArriveFPM, t.ArriveAccelFPMPerSec = TouchdownFPM, FlareAccelFPMPerSec
	}
	return t
}

// joiningAt is whether the aircraft is still flying to the join point. The
// first position asked about decides: ahead of the threshold within
// JoinConeDeg of the final course it turns straight onto the final, and
// anywhere else it flies direct to JoinNM out on the final first. An aircraft
// cleared from the far side of the field otherwise tracks the runway course
// away from it, forever.
func (a *FinalApproach) joiningAt(position Point) bool {
	if !a.now.Decided {
		a.now.Decided = true
		a.now.Join, a.now.Joining = a.joinOf(position)
	}
	return a.now.Joining
}

// AssignedSpeedEndsNM is where a speed assigned on the final ends: five
// miles from the threshold, inside which none is assigned (FAA JO 7110.65
// 5-7-1) and the crew slows to land.
const AssignedSpeedEndsNM = 5.0

// finalSchedule is how far above its final approach speed an aircraft flies
// at each distance from the threshold, as a crew configures it: flaps and
// about seventy knots over at twenty miles, forty over at twelve, twenty over
// at the final approach fix and the approach speed itself by a thousand feet
// above the runway, three and a half miles out on a three-degree path.
var finalSchedule = []struct{ nm, overKts float64 }{
	{3.5, 0}, {6, 20}, {12, 40}, {20, 70},
}

// finalSpeed is the speed an aircraft on final flies of its own accord at
// toGoNM from the threshold, going at currentKts: the schedule's, never faster
// than it is already going (a crew on final does not speed up), and never
// slower than its approach speed.
func finalSpeed(perf Performance, toGoNM, currentKts float64) float64 {
	over := finalSchedule[len(finalSchedule)-1].overKts
	for i, point := range finalSchedule {
		if toGoNM <= point.nm {
			if i == 0 {
				over = point.overKts
			} else {
				before := finalSchedule[i-1]
				over = before.overKts + (point.overKts-before.overKts)*(toGoNM-before.nm)/(point.nm-before.nm)
			}
			break
		}
	}
	return max(perf.ApproachKts, min(perf.ApproachKts+over, currentKts))
}
