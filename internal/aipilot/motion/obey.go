package motion

import (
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
	// the runways named: the route point at that runway's holding position.
	HoldShort(airport string, route []Point, runways []string) []Point
	// Variation is the magnetic variation at a point, east positive: true =
	// magnetic + variation.
	Variation(at Point) float64
	// Exit is the way off a runway for an aircraft rolling out on it: to
	// the hold line ahead and past it onto the taxiway. Nil where none.
	Exit(airport, runway string, position Point, headingDeg float64) []Point
}

// LandingDecisionFt is how far above the runway an aircraft with no landing
// clearance goes around.
const LandingDecisionFt = 200.0

// Obey is the aircraft doing what a transmission it read back instructed
// (contract/uplink.go), at an airport it is at or bound for. An element it
// has no use for (contact, squawk, information) is the pilot's or nothing.
func (f *Flight) Obey(elements []contract.Element, airport string, places Places) {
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
			f.Taxi(route, places.HoldShort(airport, route, e.HoldShort))
			f.now.ToStand = e.Runway == "" && e.Fix != ""
			if e.GiveWayAt != nil {
				f.GiveWay(*e.GiveWayAt)
			}
		case contract.ElementHoldPosition:
			f.now.Paused = true
		case contract.ElementContinueTaxi:
			// The taxi already given, hold shorts and all: it lifts the hold
			// position and never a hold short. Releasing here sent aircraft
			// held behind traffic across the runway they were told to hold
			// short of.
			f.now.Paused = false
		case contract.ElementCrossRunway:
			f.now.Paused = false
			f.Release()
		case contract.ElementLineUpAndWait:
			if runway, ok := places.Runway(airport, e.Runway); ok {
				f.LineUp(runway)
			}
		case contract.ElementClearedTakeoff:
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
				f.Heading(float64(*e.Heading) + places.Variation(f.State.Position))
			}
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
				f.Fly(legs)
			}
		case contract.ElementDescendVia:
			legs, _ := arrival(places, airport, e)
			f.DescendVia(legs)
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
				if joined {
					until := f.now.Cleared
					if e.Altitude != nil {
						until = float64(e.Altitude.Feet)
					}
					f.ApproachFrom(runway, e.Procedure, from, until)
				} else {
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
			}
		case contract.ElementClearedLand:
			// A landing clearance is a runway to land on. An aircraft caught
			// aloft close in is cleared to land with no approach clearance
			// before it, and with no final it flew on toward the field at its
			// level and circled it: into Toronto POE604 did for fifteen
			// minutes, and Tower sent two arrivals around for it (#1188).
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

// arrival is a STAR's legs for the runway the clearance named, or its legs
// for no runway where none was named or it publishes none for that one. A
// STAR that publishes its altitudes only on its runway transitions, as
// BOXUM7 into Toronto does, has no legs at all without the runway.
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
		return places.Exit(airport, runway, position, headingDeg)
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
