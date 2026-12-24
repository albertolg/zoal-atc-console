package motion

// Leg is one procedure leg resolved against navdata: its fix's position and
// its course in true degrees, which is what flying it needs. The resolver
// (navdata, the role's procedure) is the caller's.
type Leg struct {
	// Steerer is the ARINC 424 path and terminator: IF, TF, CF, DF, CA, VA, FA,
	// VM, FM, HM, HF, HA, or another, which is flown as TF where there is a
	// fix and as VM where there is none.
	Path   string
	Fix    Point
	HasFix bool
	// CourseDeg is the leg's published course or heading, converted to true.
	CourseDeg float64
	// AltitudeFt is the altitude a CA, VA, FA or HA leg ends at, and on any
	// other leg the altitude published at its fix.
	AltitudeFt float64
	// AltitudeRule is how AltitudeFt restricts the fix: "+" at or above, "-"
	// at or below, "@" at, "B" between (AltitudeFt is the top), empty where
	// nothing is published. Only a descend via flies it.
	AltitudeRule string
}

// Geometry the leg flier uses, named so a test and a reader agree.
const (
	// FixPassedNM is how close to a fix the aircraft has reached it.
	FixPassedNM = 0.5
	// InterceptPerNM is how many degrees the flier cuts toward a course per
	// mile off it, up to MaxInterceptDeg.
	InterceptPerNM  = 30.0
	MaxInterceptDeg = 45.0
	// HoldLegNM is the length of each straight side of a hold.
	HoldLegNM = 4.0
)

// clamp returns x clamped to [lo, hi].
func clamp(x, lo, hi float64) float64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// directLeg flies a direct course to a fix.
type directLeg struct {
	fix Point
}

func (d *directLeg) Steer(s State) Steer {
	track := BearingDeg(s.Position, d.fix)
	done := DistanceNM(s.Position, d.fix) <= FixPassedNM
	return Steer{
		TrackDeg: track,
		Done:     done,
	}
}

// trackLeg flies a track to a fix, cutting back onto the course.
type trackLeg struct {
	from Point
	fix  Point
}

func (t *trackLeg) Steer(s State) Steer {
	track := BearingDeg(t.from, t.fix)
	crossTrack := CrossTrackNM(t.from, t.fix, s.Position)
	intercept := crossTrack * InterceptPerNM
	track -= clamp(intercept, -MaxInterceptDeg, MaxInterceptDeg)
	track = Wrap360(track)
	done := DistanceNM(s.Position, t.fix) <= FixPassedNM ||
		AlongTrackNM(t.from, t.fix, s.Position) >= DistanceNM(t.from, t.fix)
	return Steer{
		TrackDeg: track,
		Done:     done,
	}
}

// courseLeg flies a constant course.
type courseLeg struct {
	course float64
}

func (c *courseLeg) Steer(State) Steer {
	return Steer{
		TrackDeg: c.course,
	}
}

// altitudeLeg flies a constant course at a specified altitude.
type altitudeLeg struct {
	course   float64
	altitude float64
}

func (a *altitudeLeg) Steer(s State) Steer {
	done := s.AltitudeFt >= a.altitude-LevelOffFt
	return Steer{
		TrackDeg: a.course,
		Done:     done,
	}
}

// holdLeg flies a hold pattern.
type holdLeg struct {
	fix      Point
	course   float64
	phase    int // 1: to fix, 2: outbound, 3: inbound
	arrivals int
	isHf     bool
	isHa     bool
	altitude float64
}

func (h *holdLeg) Steer(s State) Steer {
	switch h.phase {
	case 1: // to the fix
		track := BearingDeg(s.Position, h.fix)
		done := DistanceNM(s.Position, h.fix) <= FixPassedNM
		if done {
			h.arrivals++
			h.phase = 2
		}
		return Steer{
			TrackDeg: track,
			Done:     done && h.isHf && h.arrivals >= 2,
		}
	case 2: // outbound
		track := Wrap360(h.course + 180)
		done := DistanceNM(s.Position, h.fix) >= HoldLegNM
		if done {
			h.phase = 3
		}
		return Steer{
			TrackDeg: track,
			Done:     h.isHf && h.arrivals >= 2,
		}
	case 3: // inbound
		// Create a point at the start of the inbound leg
		inboundStart := Destination(h.fix, h.course+180, HoldLegNM)
		track := BearingDeg(s.Position, h.fix)
		crossTrack := CrossTrackNM(inboundStart, h.fix, s.Position)
		intercept := crossTrack * InterceptPerNM
		track -= clamp(intercept, -MaxInterceptDeg, MaxInterceptDeg)
		track = Wrap360(track)
		done := DistanceNM(s.Position, h.fix) <= FixPassedNM
		if done {
			h.arrivals++
			h.phase = 2
		}
		return Steer{
			TrackDeg: track,
			Done:     (h.isHf && h.arrivals >= 2) || (h.isHa && s.AltitudeFt >= h.altitude-LevelOffFt),
		}
	default:
		return Steer{
			TrackDeg: h.course,
			Done:     false,
		}
	}
}

// manualLeg flies a constant course, never done.
type manualLeg struct {
	course float64
}

func (m *manualLeg) Steer(State) Steer {
	return Steer{
		TrackDeg: m.course,
		Done:     false,
	}
}

// doneLeg is a leg that's already done.
type doneLeg struct{}

func (d *doneLeg) Steer(s State) Steer {
	return Steer{
		TrackDeg: s.HeadingDeg,
		Done:     true,
	}
}

// endsOnCourse is whether a finished leg left the aircraft on a course
// rather than at a fix: an altitude-terminated or manually terminated leg,
// after which a procedure expects vectors.
func endsOnCourse(g Steerer) bool {
	switch g.(type) {
	case *altitudeLeg, *manualLeg:
		return true
	}
	return false
}

// NewLeg is the steerer that flies one leg, begun at from: where the aircraft
// is, or the fix of the leg before.
//
//   - IF, DF: direct to the fix: track = BearingDeg(position, Fix). Done when
//     DistanceNM(position, Fix) <= FixPassedNM.
//   - TF: along the great circle from `from` to the fix, cutting back onto it:
//     track = BearingDeg(from, Fix) - clamp(CrossTrackNM(from, Fix, position)
//   - InterceptPerNM, -MaxInterceptDeg, +MaxInterceptDeg), wrapped to
//     [0, 360). Done when DistanceNM(position, Fix) <= FixPassedNM or the
//     aircraft is abeam or past it (AlongTrackNM(from, Fix, position) >=
//     DistanceNM(from, Fix)).
//   - CF: as TF along the course CourseDeg into the fix, the course's start
//     being Destination(Fix, CourseDeg+180, 30).
//   - CA, VA, FA: track CourseDeg; Done when position altitude >=
//     AltitudeFt - LevelOffFt.
//   - VM, FM: track CourseDeg; never Done (the controller ends them).
//   - HM, HF, HA: a hold at the fix, inbound course CourseDeg. It keeps a
//     phase, starting at "to the fix":
//     1. to the fix: track BearingDeg(position, Fix); when DistanceNM <=
//     FixPassedNM, count one arrival and go to 2.
//     2. outbound: track Wrap360(CourseDeg+180); when DistanceNM(position,
//     Fix) >= HoldLegNM, go to 3.
//     3. inbound: fly exactly as a TF leg from the point
//     Destination(Fix, CourseDeg+180, HoldLegNM) to the Fix; when within
//     FixPassedNM of the Fix, count one arrival and go to 2.
//     HF is Done on its second arrival at the fix; HA is Done as soon as the
//     altitude is >= AltitudeFt - LevelOffFt; HM is never Done.
//   - Any other path: TF where HasFix, VM where not.
//   - A fix-based path (IF, DF, TF, CF, HM, HF, HA) with no fix is Done at
//     once, on its CourseDeg.
//
// Steer never asks for a speed (SpeedKts 0) or a stop.
func NewLeg(leg Leg, from Point) Steerer {
	switch leg.Path {
	case "IF", "DF":
		if !leg.HasFix {
			return &doneLeg{}
		}
		return &directLeg{fix: leg.Fix}
	case "TF":
		if !leg.HasFix {
			return &doneLeg{}
		}
		return &trackLeg{from: from, fix: leg.Fix}
	case "CF":
		if !leg.HasFix {
			return &doneLeg{}
		}
		from = Destination(leg.Fix, leg.CourseDeg+180, 30)
		return &trackLeg{from: from, fix: leg.Fix}
	case "CA", "VA", "FA":
		return &altitudeLeg{course: leg.CourseDeg, altitude: leg.AltitudeFt}
	case "VM", "FM":
		return &manualLeg{course: leg.CourseDeg}
	case "HM", "HF", "HA":
		isHf := leg.Path == "HF"
		isHa := leg.Path == "HA"
		return &holdLeg{
			fix:      leg.Fix,
			course:   leg.CourseDeg,
			phase:    1,
			isHf:     isHf,
			isHa:     isHa,
			altitude: leg.AltitudeFt,
		}
	default:
		if leg.HasFix {
			return &trackLeg{from: from, fix: leg.Fix}
		}
		return &manualLeg{course: leg.CourseDeg}
	}
}
