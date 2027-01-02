package motion

import (
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Places resolves what an instruction names into what flying it needs. The
// console's navdata answers it; nothing here reads a file.
type Places interface {
	// Runway is a runway end at an airport.
	Runway(airport, ident string) (Runway, bool)
	// Fix is a named fix's position, the one nearest `near` where the name is
	// used more than once.
	Fix(ident string, near Point) (Point, bool)
	// Procedure is a SID, STAR or approach's legs at an airport, for a runway
	// where it serves several, resolved to positions and true courses.
	Procedure(airport, name, runway string) ([]Leg, bool)
	// ApproachFrom is an approach's legs from one of its fixes to the runway,
	// resolved the same way; false where it has no such fix.
	ApproachFrom(airport, name, runway, fix string) ([]Leg, bool)
	// MissedApproach is an approach's published missed approach, resolved
	// the same way; false where it publishes none.
	MissedApproach(airport, name, runway string) ([]Leg, bool)
	// HoldShort is where along a taxi route the aircraft stops for each of
	// the runways named: the route point at that runway's holding position. The
	// nth naming of a runway is the nth time the route goes over it.
	HoldShort(airport string, route []Point, runways []string) []Point
	// Variation is the magnetic variation at a point, east positive: true =
	// magnetic + variation.
	Variation(at Point) float64
	// Exit is the way off a runway for an aircraft rolling out on it: to
	// the hold line ahead and past it onto the taxiway, where an aircraft of this
	// size stops. Nil where none.
	Exit(airport, runway string, position Point, headingDeg float64, size Size) []Point
}

// LandingDecisionFt is how far above the runway an aircraft with no landing
// clearance goes around.
const LandingDecisionFt = 200.0

// nearHoldM is how near its hold line an aircraft can be cleared to cross before it
// has stopped there: Ground sends it to Tower from as far (ground.arrivedMeters).
const nearHoldM = 150.0

// mostCrossings is more times than one route goes over the same runway.
const mostCrossings = 8

// releasedShortOf is whether the aircraft has been let past its hold short of this
// runway and has not passed it yet.
func (f *Flight) releasedShortOf(airport, runway string, places Places) bool {
	if places == nil || f.taxi == nil || f.taxi.now.Hold == 0 {
		return false
	}
	hold := f.taxi.now.Hold - 1
	last := f.taxi.now.Holds[hold]
	return (f.taxi.shortOf(f.State, last) || f.taxi.stillShortOf(f.State, hold, f.taxi.now.Next)) && slices.Contains(f.linesOf(airport, runway, places), last)
}

// linesOf is where the route holds short of a runway, each time it goes over it.
// It is asked for more often than the taxi has holds: the first time over may have
// no line drawn.
func (f *Flight) linesOf(airport, runway string, places Places) []Point {
	return places.HoldShort(airport, f.taxi.now.Route, slices.Repeat([]string{runway}, mostCrossings))
}

// holdsAhead is where a taxi just given holds short of each runway it names, from where the
// aircraft is on it. Ground says the whole route again after a crossing, and names only what
// is still to be held short of. A runway named once there can be crossed twice on the route,
// and the crossing it means is then the one to come. The second return is which runway
// every line of those runways on the route is of, the ones behind as well: the aircraft can
// still be on that runway.
func (f *Flight) holdsAhead(airport string, route []Point, runways []string, places Places) (holds []Point, stops []RunwayStop) {
	var every []Point
	lines := map[string][]Point{}
	for _, name := range runways {
		if _, asked := lines[name]; asked {
			continue
		}
		lines[name] = places.HoldShort(airport, route, slices.Repeat([]string{name}, mostCrossings))
		runway, known := places.Runway(airport, name)
		for _, line := range lines[name] {
			if slices.Contains(every, line) {
				continue
			}
			every = append(every, line)
			if known {
				stops = append(stops, RunwayStop{Hold: line, Runway: runway})
			}
		}
	}
	slices.SortStableFunc(every, func(a, b Point) int { return slices.Index(route, a) - slices.Index(route, b) })
	whole := NewTaxi(route, every)
	whole.now.Stops = stops
	whole.join(f.State)
	ahead := every[whole.now.Hold:]
	for _, name := range runways {
		next := slices.IndexFunc(lines[name], func(line Point) bool {
			return slices.Contains(ahead, line) && !slices.Contains(holds, line)
		})
		if next >= 0 {
			holds = append(holds, lines[name][next])
		}
	}
	return holds, stops
}

// cross lets the aircraft past its next hold short, where that is of the runway
// it is cleared to cross. A hold for another runway stands, and so does the next
// one for this runway while the aircraft is still going over it the time before:
// that is the same crossing said again. With no places to tell whose line it is,
// the clearance is for the next one.
func (f *Flight) cross(airport, runway string, places Places) {
	if places == nil {
		f.Release()
		return
	}
	if f.taxi == nil || f.taxi.now.Hold >= len(f.taxi.now.Holds) {
		return
	}
	taxi := &f.taxi.now
	lines, next := f.linesOf(airport, runway, places), taxi.Holds[taxi.Hold]
	if !slices.Contains(lines, next) || f.releasedShortOf(airport, runway, places) {
		return
	}
	if taxi.Hold > 0 && slices.Contains(lines, taxi.Holds[taxi.Hold-1]) && !f.backAt(airport, runway, next, places) {
		return
	}
	f.Release()
}

// backAt is whether an aircraft that has been over a runway is at its next hold
// short of it: stopped there, or clear of the runway on that side and as near as
// Ground offers it to Tower from.
func (f *Flight) backAt(airport, name string, hold Point, places Places) bool {
	if f.taxi.Holding() {
		return true
	}
	runway, known := places.Runway(airport, name)
	if !known || DistanceNM(f.State.Position, hold)*MetresPerNM > nearHoldM {
		return false
	}
	far := Destination(runway.Threshold, runway.CourseDeg, 1)
	here, line := CrossTrackNM(runway.Threshold, far, f.State.Position), CrossTrackNM(runway.Threshold, far, hold)
	return here*line > 0 && math.Abs(here) >= math.Abs(line)
}

// Obey is the aircraft doing what a transmission it read back instructed
// (contract/uplink.go), at an airport it is at or bound for. An element it
// has no use for (contact, squawk, information) is the pilot's or nothing.
func (f *Flight) Obey(elements []contract.Element, airport string, places Places) {
	var turned *contract.Element
	for _, e := range elements {
		switch e.Kind {
		case contract.ElementClearedAsFiled:
			if e.Altitude != nil {
				f.now.Cleared = float64(e.Altitude.Feet)
			}
			f.now.Departure = e.Procedure
		case contract.ElementPushback:
			if e.FacingDeg != nil {
				f.Pushback(points(e.Route), *e.FacingDeg)
			}
		case contract.ElementTaxi:
			route := points(e.Route)
			holds, stops := f.holdsAhead(airport, route, e.HoldShort, places)
			f.Taxi(route, holds)
			f.taxi.now.Stops = stops
			f.now.ToStand = e.Runway == "" && e.Fix != ""
			if e.GiveWayAt != nil {
				f.GiveWay(*e.GiveWayAt)
			}
		case contract.ElementHoldPosition:
			f.HoldPosition()
		case contract.ElementHoldShort:
			// After "cross": the crossing is taken back. Any other hold short the
			// taxi has already.
			if f.releasedShortOf(airport, e.Runway, places) {
				f.taxi.now.Hold--
			}
		case contract.ElementContinueTaxi:
			// The taxi already given, hold shorts and all: it lifts a hold
			// position and never a hold short, which would send the aircraft
			// across the runway it was told to hold short of.
			if e.Passing != "" {
				if e.GiveWayAt == nil || f.taxi == nil || f.taxi.now.GiveWay == nil || *e.GiveWayAt != *f.taxi.now.GiveWay {
					continue // an instruction for a previous junction
				}
				f.taxi.now.Passing = e.Passing
			}
			f.now.Paused = false
		case contract.ElementCrossRunway:
			f.now.Paused = false
			f.cross(airport, e.Runway, places)
		case contract.ElementLineUpAndWait:
			if f.Phase == PhaseTakeoff || !f.State.OnGround {
				// Too late: it is on its way.
				continue
			}
			if runway, ok := places.Runway(airport, e.Runway); ok {
				f.LineUp(runway)
			}
		case contract.ElementClearedTakeoff:
			if f.Phase == PhaseTakeoff || !f.State.OnGround {
				// Said again: it is on its way.
				continue
			}
			runway, ok := places.Runway(airport, e.Runway)
			if !ok {
				continue
			}
			f.TakeOff(runway, f.now.Cleared)
			if f.now.Departure != "" {
				if legs, found := places.Procedure(airport, f.now.Departure, runway.Ident); found {
					f.legs = steerers(runway.Threshold, legs)
					if f.now.Cleared <= 0 {
						// "Climb via SID" with no level: to the top the SID
						// publishes.
						f.now.Cleared = topOf(legs)
					}
				}
			}
		case contract.ElementClimb, contract.ElementDescend, contract.ElementMaintain:
			if e.Altitude != nil {
				f.Altitude(float64(e.Altitude.Feet))
			}
		case contract.ElementFlyHeading:
			if e.Heading != nil {
				turned = &e
				f.Turn(float64(*e.Heading)+places.Variation(f.State.Position), e.Turn)
			}
		case contract.ElementThreeSixty:
			f.ThreeSixty(e.Turn == contract.TurnLeft)
		case contract.ElementSpeed:
			if e.SpeedKts != nil {
				f.Speed(float64(*e.SpeedKts))
			}
		case contract.ElementResumeSpeed:
			f.Speed(0)
		case contract.ElementDirectTo:
			if fix, ok := places.Fix(e.Fix, f.State.Position); ok {
				f.Direct(fix)
			}
		case contract.ElementClearedArrival:
			if legs, ok := arrival(places, airport, e); ok {
				f.FlyArrival(f.clearedFrom(e.Procedure, legs))
			}
		case contract.ElementDescendVia:
			legs, _ := arrival(places, airport, e)
			f.DescendVia(f.clearedFrom(e.Procedure, legs))
		case contract.ElementClearedApproach, contract.ElementClearedVisual:
			if runway, ok := places.Runway(airport, strings.TrimSpace(e.Runway)); ok {
				from, joined := []Leg(nil), false
				if e.Fix != "" {
					from, joined = places.ApproachFrom(airport, e.Procedure, runway.Ident, e.Fix)
				}
				if joined && f.flyingFrom(runway, e.Procedure) {
					// The same clearance said again: it is being flown, and
					// its first fix may be behind.
					continue
				}
				if !joined && turned == nil && f.cannotFly(runway) {
					f.now.UnableApproach = true
					continue
				}
				if joined {
					until := f.now.Cleared
					if e.Altitude != nil {
						until = float64(e.Altitude.Feet)
					}
					f.ApproachFrom(runway, e.Procedure, from, until)
				} else {
					if e.Altitude != nil {
						// "Maintain ... until established".
						f.Altitude(float64(e.Altitude.Feet))
					}
					f.Approach(runway)
				}
				f.exitVia(airport, runway.Ident, places)
				if e.Kind == contract.ElementClearedApproach && e.Procedure != "" {
					// An instrument approach clearance authorises its
					// published missed approach (FAA JO 7110.65 4-8-9),
					// which is what a go-around off it flies.
					f.now.Missed, _ = places.MissedApproach(airport, e.Procedure, runway.Ident)
					if legs, found := places.Procedure(airport, e.Procedure, runway.Ident); found && !joined {
						f.final.Via(offsetVia(runway, legs))
					}
				}
				if turned != nil && !joined {
					// "Turn left heading ..., cleared ILS ...": the heading is the
					// way to the final.
					f.MeetFinal(float64(*turned.Heading)+places.Variation(f.State.Position), turned.Turn)
				}
			}
		case contract.ElementClearedLand:
			// A landing clearance names a runway to land on. An aircraft first
			// taken over close in is cleared to land with no approach clearance
			// before it, so it is given its final here; without one it would
			// fly on at its level.
			if f.Phase == PhaseAirborne {
				if runway, ok := places.Runway(airport, strings.TrimSpace(e.Runway)); ok {
					f.Approach(runway)
					f.exitVia(airport, runway.Ident, places)
				}
			}
			f.now.LandingCleared = true
		case contract.ElementCancelApproach:
			f.BreakOff()
		case contract.ElementGoAround:
			f.GoAround()
		}
	}
}

// arrival is a STAR's legs for the runway the clearance named, or its legs for
// no runway where none was named or it publishes none for that one. Some STARs
// publish altitudes only on their runway transitions, and have no legs at all
// without the runway.
func arrival(places Places, airport string, e contract.Element) ([]Leg, bool) {
	if runway := strings.TrimSpace(e.Runway); runway != "" {
		if legs, ok := places.Procedure(airport, e.Procedure, runway); ok {
			return legs, true
		}
	}
	return places.Procedure(airport, e.Procedure, "")
}

// exitVia is the way off a runway the aircraft will roll out on.
func (f *Flight) exitVia(airport, runway string, places Places) {
	f.now.ExitAirport, f.now.ExitRunway = airport, runway
	f.exit = func(position Point, headingDeg float64) []Point {
		return places.Exit(airport, runway, position, headingDeg, f.Perf.Size)
	}
}

func points(route []geo.Point) []Point {
	out := make([]Point, len(route))
	copy(out, route)
	return out
}

// topOf is the highest altitude a procedure's legs publish, 0 where none
// does: the top altitude a climb via the SID climbs to.
func topOf(legs []Leg) float64 {
	top := 0.0
	for _, leg := range legs {
		top = max(top, leg.AltitudeFt)
	}
	return top
}
