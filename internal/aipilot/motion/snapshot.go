package motion

import (
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A snapshot is a flight as data: everything Advance and Obey read, with no
// pointer and no function in it, so another console can fly the aircraft on
// from where this one left it. Restore is its inverse.
//
// The steerer needs care: it is an interface, and is sometimes the same Taxi or
// FinalApproach the flight also holds. A restored flight must steer by that
// same value, or Release would release a Taxi that is not steering. So such a
// steerer is written as kind "taxi" or "final", and Restore points it back at
// the flight's own.

// Steerer kinds in a snapshot.
const (
	SteererDirect   = "direct"
	SteererTrack    = "track"
	SteererCourse   = "course"
	SteererAltitude = "altitude"
	SteererHold     = "hold"
	SteererManual   = "manual"
	// SteererIntercept is a heading flown until it meets a course.
	SteererIntercept = "intercept"
	// SteererDistance and SteererRadial are a course flown to a distance or a
	// radial of a navaid.
	SteererDistance = "distance"
	SteererRadial   = "radial"
	// SteererOutbound is a course flown out from a fix to a distance.
	SteererOutbound = "outbound"
	SteererDone     = "done"
	// SteererTaxi and SteererFinal are the flight's own Taxi and Final.
	SteererTaxi  = "taxi"
	SteererFinal = "final"
)

// SteererSnapshot is one steerer as data. Which fields mean anything
// depends on Kind: direct (Fix), track (From, Fix), course (CourseDeg),
// altitude (CourseDeg, AltitudeFt), hold (Fix, CourseDeg, AltitudeFt,
// HoldPhase, HoldArrivals, HoldHF, HoldHA), manual (CourseDeg), intercept
// (CourseDeg flown, and the course From to Fix it meets), distance
// (CourseDeg, Fix the navaid, DistanceNM, Side), radial (CourseDeg, Fix the
// navaid, RadialDeg), outbound (CourseDeg, From the fix, Fix the navaid,
// DistanceNM), done, taxi, final (none: they are the flight's Taxi and Final).
type SteererSnapshot struct {
	Kind         string  `json:"kind"`
	Fix          Point   `json:"fix,omitzero"`
	From         Point   `json:"from,omitzero"`
	CourseDeg    float64 `json:"course_deg,omitempty"`
	AltitudeFt   float64 `json:"altitude_ft,omitempty"`
	DistanceNM   float64 `json:"distance_nm,omitempty"`
	Side         int     `json:"side,omitempty"`
	RadialDeg    float64 `json:"radial_deg,omitempty"`
	HoldPhase    int     `json:"hold_phase,omitempty"`
	HoldArrivals int     `json:"hold_arrivals,omitempty"`
	HoldHF       bool    `json:"hold_hf,omitempty"`
	HoldHA       bool    `json:"hold_ha,omitempty"`
}

// TaxiSnapshot is a Taxi's every field: the taxi keeps itself as one.
type TaxiSnapshot struct {
	Route []Point `json:"route"`
	Holds []Point `json:"holds,omitempty"`
	// Stops are the holds whose runway is known.
	Stops []RunwayStop `json:"stops,omitempty"`
	// Next is the route point being taxied to, from the start of the leg it
	// ends (From); Hold the hold short next to stop at; Holding whether the
	// aircraft is stopped at it.
	Next    int   `json:"next"`
	Hold    int   `json:"hold"`
	From    Point `json:"from"`
	Started bool  `json:"started,omitempty"`
	Holding bool  `json:"holding,omitempty"`
	// Turning is a corner being taken: at TurnKts until lined up.
	Turning bool    `json:"turning,omitempty"`
	TurnKts float64 `json:"turn_kts,omitempty"`
	// ExitKts is the speed of a high-speed exit still being rolled along, 0 once
	// the aircraft has slowed to taxi (Flight.turnOff).
	ExitKts float64 `json:"exit_kts,omitempty"`
	// GiveWay is the join where another aircraft goes first, and GaveWay
	// whether the aircraft has gone on past waiting for it (Flight.GiveWay).
	GiveWay *Point `json:"give_way,omitempty"`
	GaveWay bool   `json:"gave_way,omitempty"`
	// Passing is the aircraft Ground confirmed is holding at the other entrance.
	Passing            string  `json:"passing,omitempty"`
	TrafficStopSeconds float64 `json:"traffic_stop_seconds,omitempty"`
	// NoseM is how far ahead of its position the aircraft's nose gear is: what
	// stops at a hold short and at the end of the route (nose.go).
	NoseM float64 `json:"nose_m,omitempty"`
}

// PushSnapshot is a Push's every field: the push keeps itself as one.
type PushSnapshot struct {
	// Route is the path the aircraft rolls along, a point every pushStepM,
	// stand first.
	Route     []Point `json:"route"`
	FacingDeg float64 `json:"facing_deg"`
	Next      int     `json:"next"`
	Done      bool    `json:"done,omitempty"`
}

// FinalSnapshot is a FinalApproach's every field: the final keeps itself as
// one.
type FinalSnapshot struct {
	Final Final `json:"final"`
	Start Point `json:"start"`
	// Decided is whether the aircraft's first position has been judged. Joining
	// is whether it is outside the cone and flying direct to Join first, false
	// again once it is reached.
	Decided bool  `json:"decided,omitempty"`
	Joining bool  `json:"joining,omitempty"`
	Join    Point `json:"join,omitzero"`
	// Via is the fixes of an offset final, and Leg the one being flown to;
	// empty for a final down the runway (offset_final.go).
	Via []Point `json:"via,omitempty"`
	Leg int     `json:"leg,omitempty"`
	// Floors is the lowest altitude allowed before each of Via, for an
	// approach flown from the fix it was cleared at (approach_path.go).
	Floors []float64 `json:"floors,omitempty"`
	// Name is the approach it is.
	Name string `json:"name,omitempty"`
	// OnHeading is the final not met yet, on the heading its clearance gave
	// (Progress.HeadingDeg, final_heading.go).
	OnHeading bool `json:"on_heading,omitempty"`
}

// Progress is what a flight has been told and how far it has got with it, the
// part of a Flight that is plain data: the flight keeps one, and a snapshot
// takes it whole.
type Progress struct {
	Runway Runway `json:"runway"`
	// Cleared is the altitude the aircraft is cleared to; HeadingDeg, where
	// HasHeading, the heading it was assigned.
	Cleared    float64 `json:"cleared,omitempty"`
	HeadingDeg float64 `json:"heading_deg,omitempty"`
	HasHeading bool    `json:"has_heading,omitempty"`
	// HeadingTurn is the way it was told to turn to HeadingDeg, until it is in the
	// air and begins to.
	HeadingTurn contract.TurnDirection `json:"heading_turn,omitempty"`
	// AirspeedKts is the airspeed it had when it was taken over coming down, and flies
	// where no speed is assigned; zero for EnRouteIASKts.
	AirspeedKts float64 `json:"airspeed_kts,omitempty"`
	// CircleDeg is what is left of a three-sixty, or of a turn told left or right,
	// being flown, positive to the right.
	CircleDeg float64 `json:"circle_deg,omitempty"`
	// Departure is the procedure the clearance named, flown after take-off.
	Departure string `json:"departure,omitempty"`
	// Paused is a taxi held where it is ("hold position") until it continues.
	Paused bool `json:"paused,omitempty"`
	// UnableApproach is an approach clearance heard last that it cannot fly.
	UnableApproach bool `json:"unable_approach,omitempty"`
	// LandingCleared is the landing clearance for the final being flown.
	LandingCleared bool `json:"landing_cleared,omitempty"`
	// Missed is the published missed approach of the instrument approach
	// being flown, which a go-around flies; nil for a visual.
	Missed []Leg `json:"missed,omitempty"`
	// Via is the procedure a descend via is flying, leg for leg with the
	// steerer and legs still ahead: its published altitudes are the
	// aircraft's to fly until an altitude, heading, direct or approach
	// replaces them. Nil for every other procedure.
	Via []Leg `json:"via,omitempty"`
	// Rolling is a take-off cleared before the aircraft was lined up: it
	// lines up and goes.
	Rolling bool `json:"rolling,omitempty"`
	// LiningUp is the taxi being flown the one onto the runway: when it is
	// done the aircraft is lined up.
	LiningUp bool `json:"lining_up,omitempty"`
	// LineUpHold is the hold short the line up let the aircraft past: the runway's.
	LineUpHold *Point `json:"line_up_hold,omitempty"`
	// ExitAirport and ExitRunway name the runway the flight's exit leaves.
	ExitAirport string `json:"exit_airport,omitempty"`
	ExitRunway  string `json:"exit_runway,omitempty"`
	// Toward is where the aircraft's own navigation takes it when nothing
	// else does: its destination, for a plan filed direct.
	Toward    Point `json:"toward,omitzero"`
	HasToward bool  `json:"has_toward,omitempty"`
	// Route is the filed route still ahead, flown point to point by the
	// aircraft's own navigation before it turns for Toward.
	Route []Point `json:"route,omitempty"`
	// RouteFrom is where the leg to the next route point starts.
	RouteFrom Point `json:"route_from,omitzero"`
	// FiledArrival is the arrival the filed route ends with, and FiledJoin the fix it
	// names beside it, where it joins the arrival.
	FiledArrival string `json:"filed_arrival,omitempty"`
	FiledJoin    Point  `json:"filed_join,omitzero"`
	// Landed is a flight that has touched down: it taxis in clean.
	Landed bool `json:"landed,omitempty"`
	// ToStand is a taxi that ends at a stand rather than a runway, and
	// AtStand one that has: a landed flight there is done flying.
	ToStand bool `json:"to_stand,omitempty"`
	AtStand bool `json:"at_stand,omitempty"`
	// PiledS is how many seconds the aircraft has been in a pile-up
	// (pileup.go).
	PiledS float64 `json:"piled_s,omitempty"`
	// FacedS is how many seconds the aircraft has stood nose to nose with another
	// (standoff.go).
	FacedS float64 `json:"faced_s,omitempty"`
	// Dressed is a flight whose attitude and configuration have been set
	// (settle). A snapshot without them restores as false, and the flight is
	// settled before it moves.
	Dressed bool `json:"dressed,omitempty"`
}

// Snapshot is a Flight's every field. Its JSON is stored state: Progress is
// embedded so its fields stay beside the others.
type Snapshot struct {
	State   State             `json:"state"`
	Perf    Performance       `json:"perf"`
	Phase   Phase             `json:"phase"`
	Targets Targets           `json:"targets"`
	Steerer *SteererSnapshot  `json:"guidance,omitempty"`
	Legs    []SteererSnapshot `json:"legs,omitempty"`
	Taxi    *TaxiSnapshot     `json:"taxi,omitempty"`
	Push    *PushSnapshot     `json:"push,omitempty"`
	Final   *FinalSnapshot    `json:"final,omitempty"`
	Progress
}

// copied is a list the flight and its snapshot do not share, nil when empty.
func copied[T any](list []T) []T { return append([]T(nil), list...) }

// clone is the taxi with lists of its own.
func (s *TaxiSnapshot) clone() TaxiSnapshot {
	out := *s
	out.Route, out.Holds = copied(s.Route), copied(s.Holds)
	return out
}

// clone is the push with a list of its own.
func (s *PushSnapshot) clone() PushSnapshot {
	out := *s
	out.Route = copied(s.Route)
	return out
}

// clone is the final with lists of its own.
func (s *FinalSnapshot) clone() FinalSnapshot {
	out := *s
	out.Via, out.Floors = copied(s.Via), copied(s.Floors)
	return out
}

// clone is the progress with lists of its own.
func (p *Progress) clone() Progress {
	out := *p
	out.Missed, out.Via, out.Route = copied(p.Missed), copied(p.Via), copied(p.Route)
	return out
}

// Snapshot is the flight as data.
func (f *Flight) Snapshot() Snapshot {
	s := Snapshot{State: f.State, Perf: f.Perf, Phase: f.Phase, Targets: f.targets, Progress: f.now.clone()}
	if f.taxi != nil {
		s.Taxi = new(f.taxi.now.clone())
	}
	if f.push != nil {
		s.Push = new(f.push.now.clone())
	}
	if f.final != nil {
		s.Final = new(f.final.now.clone())
	}
	if f.steerer != nil {
		s.Steerer = new(snapshotSteerer(f.steerer, f.taxi, f.final))
	}
	for _, g := range f.legs {
		s.Legs = append(s.Legs, snapshotSteerer(g, f.taxi, f.final))
	}
	return s
}

// Restore is the flight a snapshot was taken of. places finds the way off
// the runway again where the snapshot names one (ExitRunway non-empty: the
// flight's exit is rebuilt with exitVia(ExitAirport, ExitRunway, places));
// nil places leaves it without one. An unknown steerer kind is an error.
func Restore(s Snapshot, places Places) (*Flight, error) {
	f := &Flight{State: s.State, Perf: s.Perf, Phase: s.Phase, targets: s.Targets, now: s.Progress.clone()}
	if s.Taxi != nil {
		f.taxi = &Taxi{now: s.Taxi.clone()}
	}
	if s.Push != nil {
		f.push = &Push{now: s.Push.clone()}
	}
	if s.Final != nil {
		f.final = &FinalApproach{now: s.Final.clone()}
	}

	if s.Steerer != nil {
		g, err := restoreSteerer(*s.Steerer, f.taxi, f.final)
		if err != nil {
			return nil, err
		}
		f.steerer = g
	}

	for _, leg := range s.Legs {
		g, err := restoreSteerer(leg, f.taxi, f.final)
		if err != nil {
			return nil, err
		}
		f.legs = append(f.legs, g)
	}

	if s.ExitRunway != "" && places != nil {
		f.exitVia(s.ExitAirport, s.ExitRunway, places)
	}

	return f, nil
}

// snapshotSteerer is one steerer as data, given the flight's own taxi and
// final so the steerer that is one of them is written as such.
func snapshotSteerer(g Steerer, taxi *Taxi, final *FinalApproach) SteererSnapshot {
	switch v := g.(type) {
	case *Taxi:
		if taxi != nil && v == taxi {
			return SteererSnapshot{Kind: SteererTaxi}
		}
	case *FinalApproach:
		if final != nil && v == final {
			return SteererSnapshot{Kind: SteererFinal}
		}
	case *directLeg:
		return SteererSnapshot{Kind: SteererDirect, Fix: v.fix}
	case *trackLeg:
		return SteererSnapshot{Kind: SteererTrack, From: v.from, Fix: v.fix}
	case *courseLeg:
		return SteererSnapshot{Kind: SteererCourse, CourseDeg: v.course}
	case *altitudeLeg:
		return SteererSnapshot{Kind: SteererAltitude, CourseDeg: v.course, AltitudeFt: v.altitude}
	case *holdLeg:
		return SteererSnapshot{Kind: SteererHold, Fix: v.fix, CourseDeg: v.course, HoldPhase: v.phase,
			HoldArrivals: v.arrivals, HoldHF: v.isHf, HoldHA: v.isHa, AltitudeFt: v.altitude}
	case *manualLeg:
		return SteererSnapshot{Kind: SteererManual, CourseDeg: v.course}
	case *interceptLeg:
		return SteererSnapshot{Kind: SteererIntercept, CourseDeg: v.course, From: v.from, Fix: v.to}
	case *distanceLeg:
		return SteererSnapshot{Kind: SteererDistance, CourseDeg: v.course, Fix: v.navaid, DistanceNM: v.distance, Side: v.side}
	case *radialLeg:
		return SteererSnapshot{Kind: SteererRadial, CourseDeg: v.course, Fix: v.navaid, RadialDeg: v.radial}
	case *outboundLeg:
		return SteererSnapshot{Kind: SteererOutbound, CourseDeg: v.course, From: v.fix, Fix: v.navaid, DistanceNM: v.distance}
	case *doneLeg:
		return SteererSnapshot{Kind: SteererDone}
	default:
		return SteererSnapshot{Kind: SteererDone}
	}
	return SteererSnapshot{Kind: SteererDone}
}

// restoreSteerer is the inverse of snapshotSteerer.
func restoreSteerer(s SteererSnapshot, taxi *Taxi, final *FinalApproach) (Steerer, error) {
	switch s.Kind {
	case SteererTaxi:
		if taxi == nil {
			return nil, fmt.Errorf("motion: snapshot steerer is the taxi, and there is none")
		}
		return taxi, nil
	case SteererFinal:
		if final == nil {
			return nil, fmt.Errorf("motion: snapshot steerer is the final, and there is none")
		}
		return final, nil
	case SteererDirect:
		return &directLeg{fix: s.Fix}, nil
	case SteererTrack:
		return &trackLeg{from: s.From, fix: s.Fix}, nil
	case SteererCourse:
		return &courseLeg{course: s.CourseDeg}, nil
	case SteererAltitude:
		return &altitudeLeg{course: s.CourseDeg, altitude: s.AltitudeFt}, nil
	case SteererHold:
		return &holdLeg{fix: s.Fix, course: s.CourseDeg, phase: s.HoldPhase,
			arrivals: s.HoldArrivals, isHf: s.HoldHF, isHa: s.HoldHA, altitude: s.AltitudeFt}, nil
	case SteererManual:
		return &manualLeg{course: s.CourseDeg}, nil
	case SteererIntercept:
		return &interceptLeg{course: s.CourseDeg, from: s.From, to: s.Fix}, nil
	case SteererDistance:
		return &distanceLeg{course: s.CourseDeg, navaid: s.Fix, distance: s.DistanceNM, side: s.Side}, nil
	case SteererRadial:
		return &radialLeg{course: s.CourseDeg, navaid: s.Fix, radial: s.RadialDeg}, nil
	case SteererOutbound:
		return &outboundLeg{fix: s.From, course: s.CourseDeg, navaid: s.Fix, distance: s.DistanceNM}, nil
	case SteererDone:
		return &doneLeg{}, nil
	default:
		return nil, fmt.Errorf("motion: unknown steerer kind %q", s.Kind)
	}
}
