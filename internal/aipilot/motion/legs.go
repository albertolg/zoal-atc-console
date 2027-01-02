package motion

// Leg is one procedure leg resolved against navdata: its fix's position and
// its course in true degrees, which is what flying it needs. The resolver
// (navdata, the role's procedure) is the caller's.
type Leg struct {
	// Path is the ARINC 424 path and terminator: IF, TF, CF, DF, CA, VA, FA,
	// VI, CI, VD, CD, VR, CR, FC, FD, VM, FM, HM, HF, HA, or another, which is flown as TF
	// where there is a fix and as VM where there is none.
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
	// Navaid is where the end of a VD, CD, VR, CR or FD leg is measured from, and on
	// an FC leg its own fix. DistanceNM is how far from it the leg ends, and RadialDeg the true bearing from it,
	// above 0 to 360, that a VR or CR leg ends on. Zero where the end is not known.
	Navaid     Point   `json:",omitzero"`
	DistanceNM float64 `json:",omitempty"`
	RadialDeg  float64 `json:",omitempty"`
}

// Geometry the leg flier uses.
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

// directLeg flies a direct course to a fix. One too near to turn to is flown on
// from, until there is room to turn back over it: it is never left out.
type directLeg struct {
	fix Point
}

func (d *directLeg) Steer(s State) Steer {
	track := BearingDeg(s.Position, d.fix)
	if insideTurn(s, d.fix) {
		track = s.HeadingDeg
	}
	done := DistanceNM(s.Position, d.fix) <= FixPassedNM
	return Steer{
		TrackDeg: track,
		Done:     done,
	}
}

// insideTurn is whether a fix lies inside the circle the aircraft flies turning to
// it as steeply as it may. It would go round that fix and never reach it: at 420
// knots the circle is eleven miles across.
//
// A turn begun is held on to: it may pass the fix by all of FixPassedNM, and one not
// begun by half of it. Without that the small error of each step would end the turn.
func insideTurn(s State, fix Point) bool {
	side := 1.0
	if AngleDiff(s.HeadingDeg, BearingDeg(s.Position, fix)) < 0 {
		side = -1
	}
	rate := AirTurnRateDegPerSec(s.GroundspeedKts)
	turning := clamp(side*s.TurnRateDegPerSec/rate, -1, 1)
	milesPerSec := s.GroundspeedKts / 3600
	radius := milesPerSec / rad(rate)
	// It flies on while it rolls into the bank.
	rolling := (1 - turning) * rate / TurnAccelDegPerSec2Kts(s.GroundspeedKts) / 2 * milesPerSec
	centre := Destination(Destination(s.Position, s.HeadingDeg, rolling), Wrap360(s.HeadingDeg+90*side), radius)
	return DistanceNM(centre, fix) < radius-FixPassedNM/2*(1+max(0, turning))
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

// altitudeLeg flies a constant course until the aircraft reaches an altitude.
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
		// The inbound leg begins HoldLegNM before the fix.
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
//   - IF, DF: direct to the fix. Done within FixPassedNM of it. Straight on first
//     while the fix is too near to turn to (insideTurn).
//   - TF: along the great circle from `from` to the fix, cutting back onto it by
//     InterceptPerNM up to MaxInterceptDeg. Done within FixPassedNM of the fix,
//     or abeam or past it.
//   - CF: as TF, along the course CourseDeg into the fix.
//   - CA, VA, FA: track CourseDeg. Done within LevelOffFt of AltitudeFt or
//     above.
//   - VI, CI: Done at once. Where they end depends on the leg after them, so
//     steerers builds them (newIntercept).
//   - VM, FM: track CourseDeg, never Done: the controller ends them.
//   - HM, HF, HA: a hold at the fix, inbound course CourseDeg. To the fix, then
//     outbound until HoldLegNM away, then inbound as a TF leg to the fix, and
//     round again. HF is Done on its second arrival at the fix; HA inbound,
//     once within LevelOffFt of AltitudeFt or above; HM never.
//   - VD, CD: track CourseDeg. Done DistanceNM from Navaid (distanceLeg).
//   - VR, CR: track CourseDeg. Done on RadialDeg from Navaid (radialLeg).
//     Either is done at once where its end or its course is not known.
//   - FC, FD: out from the fix along CourseDeg, cutting back onto it as TF does.
//     Done DistanceNM from Navaid (outboundLeg). Flown as TF where its end or its
//     course is not known.
//   - Any other path: TF where HasFix, VM where not.
//   - IF, DF, TF or CF with no fix is Done at once, on the present heading.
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
		from = Destination(leg.Fix, leg.CourseDeg+180, CourseLineNM)
		return &trackLeg{from: from, fix: leg.Fix}
	case "CA", "VA", "FA":
		return &altitudeLeg{course: leg.CourseDeg, altitude: leg.AltitudeFt}
	case "VI", "CI":
		return &doneLeg{}
	case "VD", "CD":
		if leg.CourseDeg == 0 || leg.DistanceNM <= 0 {
			return &doneLeg{}
		}
		return &distanceLeg{course: leg.CourseDeg, navaid: leg.Navaid, distance: leg.DistanceNM}
	case "VR", "CR":
		if leg.CourseDeg == 0 || leg.RadialDeg <= 0 {
			return &doneLeg{}
		}
		return &radialLeg{course: leg.CourseDeg, navaid: leg.Navaid, radial: leg.RadialDeg}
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
		if endsFromAFix(leg) {
			return &outboundLeg{fix: leg.Fix, course: leg.CourseDeg, navaid: leg.Navaid, distance: leg.DistanceNM}
		}
		if leg.HasFix {
			return &trackLeg{from: from, fix: leg.Fix}
		}
		return &manualLeg{course: leg.CourseDeg}
	}
}
