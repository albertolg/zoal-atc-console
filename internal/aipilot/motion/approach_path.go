package motion

import "math"

// An approach flown from the fix it was cleared at.
//
// Cleared for an approach, an aircraft flew to the final from wherever it was.
// Into Queenstown the approaches to 23 have none: they turn between the
// mountains to half a mile from the threshold, and the aircraft flew straight
// through them (#1445). A clearance that names the fix the approach is joined
// at is flown along what was left of the arrival to that fix, or direct to it,
// and then along the approach's legs, turns included.
//
// It is an offset final (offset_final.go) whose fixes are the whole path, so
// the descent is planned by the miles still to fly on it.

const (
	// arcStepDeg and arcStepLeastNM are how finely a turn is drawn as straight
	// lines: a point every so many degrees, and none nearer than that.
	arcStepDeg     = 10.0
	arcStepLeastNM = 0.4
	// floorsEndNM is how far before the threshold the altitudes published at
	// the fixes stop holding the aircraft up: inside it, it is on the path down
	// to the runway.
	floorsEndNM = 5.0
	// scheduleFromNM is where the approach's own speeds begin (finalSchedule).
	// Further out the aircraft keeps the speed it has.
	scheduleFromNM = 20.0
)

// approachPath is the points an approach is flown by and the lowest altitude
// allowed before each, zero where none is published.
type approachPath struct {
	points []Point
	floors []float64
	// course is the true course the path arrives at its last point on.
	course float64
}

func (p *approachPath) add(to Point, floorFt float64) {
	if n := len(p.points); n > 0 {
		if DistanceNM(p.points[n-1], to) < atThresholdNM {
			// The same place: a fix that ends one leg and begins the next.
			p.floors[n-1] = max(p.floors[n-1], floorFt)
			return
		}
		p.course = Wrap360(BearingDeg(to, p.points[n-1]) + 180)
	}
	p.points, p.floors = append(p.points, to), append(p.floors, floorFt)
}

// turn adds a radius-to-fix leg. The arc leaves the last point on the course
// the path arrived there on, which with its two ends is the whole of it: the
// aircraft turns through twice the angle between that course and the straight
// line to the fix.
func (p *approachPath) turn(to Point, floorFt float64) {
	if len(p.points) < 2 {
		p.add(to, floorFt)
		return
	}
	from, tangent := p.points[len(p.points)-1], p.course
	chord := DistanceNM(from, to)
	half := AngleDiff(tangent, BearingDeg(from, to))
	across := math.Sin(math.Abs(rad(half)))
	if across < 0.01 || chord < atThresholdNM {
		p.add(to, floorFt)
		return
	}
	radius := chord / (2 * across)
	length := radius * math.Abs(rad(2*half))
	steps := int(max(1, min(math.Ceil(math.Abs(2*half)/arcStepDeg), math.Floor(length/arcStepLeastNM))))
	for i := 1; i < steps; i++ {
		part := half * float64(i) / float64(steps)
		p.points = append(p.points, Destination(from, tangent+part, 2*radius*math.Sin(math.Abs(rad(part)))))
		p.floors = append(p.floors, 0)
	}
	p.points, p.floors = append(p.points, to), append(p.floors, floorFt)
	p.course = Wrap360(tangent + 2*half)
}

// floorOf is the altitude a leg publishes that the aircraft is not to be below
// before its fix.
func floorOf(leg Leg) float64 {
	if leg.AltitudeRule == "+" || leg.AltitudeRule == "@" {
		return leg.AltitudeFt
	}
	return 0
}

// ApproachFrom flies the named approach to a runway along its legs, the first of which
// is the fix it was cleared at: along the arrival the aircraft is flying where
// that ends at the fix, and otherwise direct to it, not below untilFt before
// it.
func (f *Flight) ApproachFrom(runway Runway, name string, legs []Leg, untilFt float64) {
	if len(legs) == 0 || !legs[0].HasFix {
		f.Approach(runway)
		return
	}
	path := f.pathTo(legs[0].Fix)
	path.add(legs[0].Fix, max(floorOf(legs[0]), min(untilFt, f.State.AltitudeFt)))
	for _, leg := range legs[1:] {
		switch {
		case offPath(leg, runway):
		case leg.Path == "RF":
			path.turn(leg.Fix, floorOf(leg))
		default:
			path.add(leg.Fix, floorOf(leg))
		}
	}
	f.Approach(runway)
	if len(path.points) < 2 {
		return
	}
	// Nothing holds it up close in, where the path leads down to the runway.
	toGo := DistanceNM(path.points[len(path.points)-1], runway.Threshold)
	for i := len(path.points) - 1; i >= 0 && toGo < floorsEndNM; i-- {
		path.floors[i] = 0
		if i > 0 {
			toGo += DistanceNM(path.points[i-1], path.points[i])
		}
	}
	f.final.Via(path.points)
	f.final.now.Floors, f.final.now.Decided, f.final.now.Name = path.floors, true, name
}

// flyingFrom is this approach to this runway already being flown from a fix.
// Another approach to the runway is a new clearance.
func (f *Flight) flyingFrom(runway Runway, name string) bool {
	return f.Phase == PhaseFinal && f.final.now.Name != "" && f.final.now.Name == name && f.now.Runway.Ident == runway.Ident
}

// offPath is a leg the path is not drawn through: one with no fix, a hold, which
// is cleared straight-in past (FAA JO 7110.65 4-8-1), and the runway, which is
// flown to on its own course.
func offPath(leg Leg, runway Runway) bool {
	return !leg.HasFix || isHold(leg) || DistanceNM(leg.Fix, runway.Threshold) < atThresholdNM
}

func isHold(leg Leg) bool {
	switch leg.Path {
	case "HM", "HF", "HA", "PI":
		return true
	}
	return false
}

// pathTo is the way to a fix from where the aircraft is: what is left of the
// procedure or filed route it is flying, where that leads there, and otherwise
// straight.
func (f *Flight) pathTo(fix Point) *approachPath {
	direct := &approachPath{points: []Point{f.State.Position}, floors: []float64{0}}
	if f.now.HasHeading {
		return direct
	}
	remaining := f.legs
	if f.steerer != nil {
		remaining = append([]Steerer{f.steerer}, f.legs...)
	}
	path := &approachPath{}
	if len(remaining) > 0 {
		for i, steerer := range remaining {
			floor := 0.0
			if ahead := len(f.now.Via) - len(remaining) + i; ahead >= 0 && len(f.now.Via) > 0 {
				floor = floorOf(f.now.Via[ahead])
			}
			from, to := f.State.Position, Point{}
			switch leg := steerer.(type) {
			case *trackLeg:
				from, to = leg.from, leg.fix
			case *directLeg:
				to = leg.fix
			default:
				return direct
			}
			if i == 0 {
				path.add(from, 0)
			}
			path.add(to, floor)
			if DistanceNM(to, fix) < FixPassedNM {
				return path
			}
		}
		return direct
	}
	path.add(f.now.RouteFrom, 0)
	for _, point := range f.now.Route {
		path.add(point, 0)
		if DistanceNM(point, fix) < FixPassedNM {
			return path
		}
	}
	return direct
}

// floorFt is the altitude the aircraft is not to be below yet: the highest
// published at a fix still ahead.
func (a *FinalApproach) floorFt() float64 {
	floor := 0.0
	for i := a.now.Leg; a.offset() && i < len(a.now.Floors); i++ {
		floor = max(floor, a.now.Floors[i])
	}
	return floor
}

// heldUp is the vertical targets with the published altitudes kept: down to
// the floor and no lower until the fix it is published at is passed.
func (a *FinalApproach) heldUp(t Targets, altitudeFt float64) Targets {
	floor := a.floorFt()
	if floor <= 0 || t.AltitudeFt >= floor {
		return t
	}
	if altitudeFt <= floor {
		return Targets{AltitudeFt: altitudeFt, HasAltitude: true}
	}
	return Targets{AltitudeFt: floor, HasAltitude: true, VerticalSpeedFPM: t.VerticalSpeedFPM}
}
