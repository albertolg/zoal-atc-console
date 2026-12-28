package contract

import "strings"

// ProcedureKind is what a published procedure is for.
type ProcedureKind string

const (
	ProcedureSID      ProcedureKind = "sid"
	ProcedureSTAR     ProcedureKind = "star"
	ProcedureApproach ProcedureKind = "approach"
)

// Procedure is one published instrument procedure at one airport.
//
// It is what a controller says about a procedure and what it needs to know to
// say it: the name, the runways and transitions, and the legs an aircraft
// flies, with each fix, how the leg ends, and its published course and
// altitude. What nothing here uses, such as arc radii, stays in the file.
type Procedure struct {
	Kind  ProcedureKind `json:"kind"`
	Ident string        `json:"ident"`
	// Approach is the kind of approach this is, decoded from the first letter
	// of its identifier: an "I07" is an ILS to runway 07. Empty for a departure
	// or an arrival.
	Approach ApproachKind `json:"approach,omitempty"`
	// Runways are the ends this procedure serves, as a runway is named rather
	// than as the file writes it: "07", not "RW07".
	Runways []string `json:"runways,omitempty"`
	// AllRunways is the file saying this procedure serves every runway the
	// field has: the runway transition column reads ALL rather than naming
	// them, as many arrivals do.
	AllRunways bool `json:"all_runways,omitempty"`
	// Transitions are the named ways on and off it: the enroute fixes a
	// departure ends at or an arrival begins from.
	Transitions []string `json:"transitions,omitempty"`
	// ClimbToFt is the first altitude a departure procedure publishes for a
	// runway, zero where it publishes none. It is not the altitude a controller
	// issues: it is often only where the first leg ends and the turn begins,
	// such as a thousand feet.
	ClimbToFt int `json:"climb_to_ft,omitempty"`
	// RadarVectored reports that this procedure contains a segment flown on
	// vectors: a leg the file terminates manually rather than at a fix, an
	// altitude or a distance.
	//
	// It decides which altitude phraseology applies. FAA JO 7110.65BB 4-3-2 e.5
	// says a SID with a radar vector segment is issued with "maintain
	// (altitude)"; e.4 says one with published crossing restrictions and no
	// vector segment is issued with "climb via SID". They are not
	// interchangeable: note 2 under e.5 records that "maintain (altitude)"
	// alone cancels published SID altitude restrictions unless they are
	// restated.
	RadarVectored bool `json:"radar_vectored,omitempty"`
	// Segments are the legs the procedure is flown as, one segment per way
	// through it: each runway transition, the common route and each enroute or
	// approach transition. They say what the identifier cannot: which heading a
	// vector leg publishes and which fix the aircraft rejoins after it. Turning
	// toward the transition's own fix instead would skip the published fixes
	// between.
	Segments []ProcedureSegment `json:"segments,omitempty"`
}

// SegmentKind is which part of a procedure a segment is.
type SegmentKind string

const (
	// SegmentRunway is a runway transition: off a runway for a departure,
	// onto one for an arrival.
	SegmentRunway SegmentKind = "runway"
	// SegmentCommon is the route every transition shares.
	SegmentCommon SegmentKind = "common"
	// SegmentEnroute is an enroute transition for a departure or an arrival,
	// and an approach transition for an approach.
	SegmentEnroute SegmentKind = "enroute"
	// SegmentFinal is an approach's own final segment.
	SegmentFinal SegmentKind = "final"
)

// ProcedureSegment is one way through a procedure, in the order it is flown.
type ProcedureSegment struct {
	Kind SegmentKind `json:"kind"`
	// Transition is the name the file gives it: a runway ("RW33L", "RW15B"),
	// an enroute fix ("MIGLO"), or empty for a common route.
	Transition string `json:"transition,omitempty"`
	// Runways are the ends a runway transition serves, as a runway is named.
	Runways []string       `json:"runways,omitempty"`
	Legs    []ProcedureLeg `json:"legs"`
}

// ProcedureLeg is one leg as published.
type ProcedureLeg struct {
	// Fix is the fix the leg ends at or is flown from; empty on a heading leg.
	Fix string `json:"fix,omitempty"`
	// Path is the ARINC 424 path and terminator: IF, TF, DF, CF, VA, VM, FM
	// and the rest. It is what says a leg ends at a fix, at an altitude, or
	// wherever ATC says.
	Path string `json:"path"`
	// CourseDeg is the published magnetic course or heading, whole degrees,
	// zero where the leg publishes none.
	CourseDeg int `json:"course_deg,omitempty"`
	// TrueCourseDeg is the course where the file publishes it true rather than
	// magnetic, as fields near the poles do, and CourseDeg is then zero. It is for
	// flying the leg: said as a heading it would be wrong by the variation.
	TrueCourseDeg int `json:"true_course_deg,omitempty"`
	// AltitudeFt and AltitudeRule are the published restriction: "+" at or
	// above, "-" at or below, "@" at, "B" between, empty where there is none.
	AltitudeFt   int    `json:"altitude_ft,omitempty"`
	AltitudeRule string `json:"altitude_rule,omitempty"`
	// SpeedKts and SpeedRule are the published speed restriction at the fix:
	// "-" at or below, "+" at or above, "@" at. Zero where none is published.
	SpeedKts  int    `json:"speed_kts,omitempty"`
	SpeedRule string `json:"speed_rule,omitempty"`
	// DescentDeg is the angle the leg is published to come down at to its fix,
	// in degrees: 3 on most finals. Zero where none is published.
	DescentDeg float64 `json:"descent_deg,omitempty"`
	// Role is what the fix is to the approach, as the chart labels it: the
	// initial, intermediate or final approach fix, the missed approach point,
	// a holding fix. Empty where the fix has no named role.
	Role FixRole `json:"role,omitempty"`
	// Missed marks a leg of the missed approach procedure. A path through an
	// approach ends at the missed approach point; these legs are what an
	// aircraft flies after it.
	Missed bool `json:"missed,omitempty"`
	// End is where a VD, CD, VR, CR, FC or FD leg ends. Empty on every other leg.
	End LegEnd `json:"end,omitzero"`
}

// LegEnd is the end of a leg that is flown to a distance or a radial of a navaid,
// or to a distance from the fix it leaves (FC), as published.
type LegEnd struct {
	// Navaid is the ident of the navaid, and Region the ICAO region it is in. Both
	// are empty on an FC leg.
	Navaid string `json:"navaid,omitempty"`
	Region string `json:"region,omitempty"`
	// LatitudeDeg and LongitudeDeg are where the navaid is, both zero where no
	// file has it.
	LatitudeDeg  float64 `json:"latitude_deg,omitempty"`
	LongitudeDeg float64 `json:"longitude_deg,omitempty"`
	// DistanceNM is the distance a VD, CD, FC or FD leg ends at, zero on the others.
	DistanceNM float64 `json:"distance_nm,omitempty"`
	// RadialDeg is the radial a VR or CR leg ends on, 360 for north and zero on
	// the others. It is magnetic by the station: true = RadialDeg + VariationDeg.
	RadialDeg    float64 `json:"radial_deg,omitempty"`
	VariationDeg float64 `json:"variation_deg,omitempty"`
}

// LegEndOf is the end of a leg measured from a navaid: its distance where the leg
// ends at one, its radial where it ends on one. An FC's distance is from its own
// fix, whatever navaid is written beside it. Empty for any other leg, and where
// the file publishes no such end.
func LegEndOf(path, navaid, region string, distanceNM, radialDeg float64) LegEnd {
	end := LegEnd{Navaid: strings.ToUpper(strings.TrimSpace(navaid)), Region: strings.ToUpper(strings.TrimSpace(region))}
	switch path {
	case "FC":
		return LegEnd{DistanceNM: max(distanceNM, 0)}
	case "VD", "CD", "FD":
		end.DistanceNM = distanceNM
	case "VR", "CR":
		end.RadialDeg = radialDeg
	}
	if end.Navaid == "" || end.DistanceNM <= 0 && end.RadialDeg <= 0 {
		return LegEnd{}
	}
	return end
}

// FixRole is the part a fix plays in an approach (ARINC 424 5.17, the fourth
// character of the waypoint description code).
type FixRole string

const (
	FixInitialApproach     FixRole = "iaf"
	FixIntermediate        FixRole = "if"
	FixFinalApproachCourse FixRole = "facf"
	FixFinalApproach       FixRole = "faf"
	FixMissedApproachPoint FixRole = "map"
	FixHolding             FixRole = "hold"
)

// FixRoleOf reads the role out of the description code's fourth character.
func FixRoleOf(code byte) FixRole {
	switch code {
	case 'A', 'C', 'D':
		return FixInitialApproach
	case 'B':
		return FixIntermediate
	case 'I':
		return FixFinalApproachCourse
	case 'F':
		return FixFinalApproach
	case 'M':
		return FixMissedApproachPoint
	case 'H':
		return FixHolding
	}
	return ""
}

// MissedApproach is the legs an aircraft flies after the missed approach
// point, in order: empty where the procedure publishes none or is not an
// approach.
func (p *Procedure) MissedApproach() []ProcedureLeg {
	var legs []ProcedureLeg
	for _, segment := range p.Segments {
		if segment.Kind != SegmentFinal {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Missed {
				legs = append(legs, leg)
			}
		}
		if len(legs) > 0 {
			return legs
		}
	}
	return legs
}

// Vectored reports a leg the file ends manually rather than at a fix, an
// altitude or a distance: it is flown until ATC gives the next instruction.
func (l *ProcedureLeg) Vectored() bool {
	return l.Path == "VM" || l.Path == "FM"
}

// Path is the procedure as an aircraft flies it off one runway and onto one
// transition: the runway transition, the common route, then the enroute
// transition for a departure, and the reverse for an arrival. A fix that ends
// one segment and begins the next is flown once. A runway or transition the
// procedure does not publish contributes nothing, so a caller that names
// neither gets the common route alone.
func (p *Procedure) Path(runway, transition string) []ProcedureLeg {
	return p.path(runway, transition, func(*ProcedureLeg) bool { return false })
}

// Flown is Path for whoever flies the procedure rather than reads its fixes: a
// leg flown out from a fix to a distance (FC, FD) is kept after the leg that ends
// at that fix.
func (p *Procedure) Flown(runway, transition string) []ProcedureLeg {
	return p.path(runway, transition, func(leg *ProcedureLeg) bool { return leg.Path == "FC" || leg.Path == "FD" })
}

// path is the legs in the order they are flown, without a leg at the fix the one
// before it ends at, unless own says it is a leg of its own.
func (p *Procedure) path(runway, transition string, own func(*ProcedureLeg) bool) []ProcedureLeg {
	var runwaySegment, common, enroute, final *ProcedureSegment
	wantedRunway := NormalizeRunway(runway)
	wantedTransition := strings.ToUpper(strings.TrimSpace(transition))
	for i := range p.Segments {
		segment := &p.Segments[i]
		switch segment.Kind {
		case SegmentRunway:
			if strings.EqualFold(segment.Transition, "ALL") && runwaySegment == nil && wantedRunway != "" {
				runwaySegment = segment
			}
			for _, end := range segment.Runways {
				if wantedRunway != "" && NormalizeRunway(end) == wantedRunway {
					runwaySegment = segment
				}
			}
		case SegmentCommon:
			if common == nil {
				common = segment
			}
		case SegmentEnroute:
			if wantedTransition != "" && strings.EqualFold(segment.Transition, wantedTransition) {
				enroute = segment
			}
		case SegmentFinal:
			if final == nil {
				final = segment
			}
		}
	}
	var order []*ProcedureSegment
	switch p.Kind {
	case ProcedureSID:
		order = []*ProcedureSegment{runwaySegment, common, enroute}
	case ProcedureSTAR:
		order = []*ProcedureSegment{enroute, common, runwaySegment}
	default:
		order = []*ProcedureSegment{enroute, final}
	}
	var legs []ProcedureLeg
	for _, segment := range order {
		if segment == nil {
			continue
		}
		for _, leg := range segment.Legs {
			if leg.Missed {
				// The path is the approach to the missed approach point;
				// what follows it is MissedApproach.
				break
			}
			if n := len(legs); n > 0 && leg.Fix != "" && legs[n-1].Fix == leg.Fix && !own(&leg) {
				// The joining fix, published at the end of one segment and
				// again as the start of the next. What the fix is to the
				// approach is written on the approach's own copy of it.
				if legs[n-1].Role == "" {
					legs[n-1].Role = leg.Role
				}
				continue
			}
			legs = append(legs, leg)
		}
	}
	return legs
}

// VectorSegment is what a procedure publishes about the vectors in it, off one
// runway onto one transition: the heading its first vectored leg publishes, and
// the first fix after that leg, which is where the aircraft rejoins the
// procedure. found is false where the path has no vectored leg. The heading is
// zero and the fix empty where the file publishes none, as in a procedure that
// ends in vectors.
func (p *Procedure) VectorSegment(runway, transition string) (headingDeg int, rejoin string, found bool) {
	legs := p.Path(runway, transition)
	for i, leg := range legs {
		if !leg.Vectored() {
			continue
		}
		for _, after := range legs[i+1:] {
			if after.Fix != "" {
				return leg.CourseDeg, after.Fix, true
			}
		}
		return leg.CourseDeg, "", true
	}
	return 0, "", false
}

// Gate is the fix an arrival's transitions converge on, where aircraft come in
// over it: the first fix of its common route, or of its first enroute transition
// where it has no common route. Empty for any other kind of procedure.
func (p *Procedure) Gate() string {
	if p.Kind != ProcedureSTAR {
		return ""
	}
	for _, kind := range []SegmentKind{SegmentCommon, SegmentEnroute} {
		for _, segment := range p.Segments {
			if segment.Kind != kind {
				continue
			}
			for _, leg := range segment.Legs {
				if leg.Fix != "" {
					return leg.Fix
				}
			}
		}
	}
	return ""
}

// Serves reports whether a procedure is published for a runway end.
func (p *Procedure) Serves(runway string) bool {
	wanted := NormalizeRunway(runway)
	if wanted == "" {
		return false
	}
	if p.AllRunways {
		return true
	}
	for _, end := range p.Runways {
		if NormalizeRunway(end) == wanted {
			return true
		}
	}
	return false
}
