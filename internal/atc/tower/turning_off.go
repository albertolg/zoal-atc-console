package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft turning off the runway it landed on.
//
// It is clear of the runway "when all parts of the aircraft are beyond the runway edge and
// there are no restrictions to its continued movement beyond the applicable runway holding
// position marking" (Pilot/Controller Glossary, Clear of the Runway). That is some seconds
// before it is over the hold line, and an arrival a mile out has only seconds. So the runway
// goes back at the edge, and the aircraft stays here until it is past the line.

const (
	// reasonClearOfRunway is a runway given back by an arrival still on its way to the line.
	reasonClearOfRunway = "arrival_clear_of_the_runway"
	// clearedInSeconds is how much sooner than the arrival behind is at the threshold an
	// aircraft has to be clear for the arrival to wait for it: for the next reports of both.
	clearedInSeconds = 5.0
	// leavingDeg is how far off the runway's course an aircraft leaving it is. A rapid exit
	// begins gently: SWA3428's leader had turned 16 degrees with its tail nearly off. How soon
	// it is clear is worked out from how fast that takes it sideways.
	leavingDeg = 10.0
	// stepMeters is how far ahead of an aircraft is looked to see which way it goes.
	stepMeters = 10.0
)

// mover is an aircraft on the ground, whether it is this flight or a track.
type mover struct {
	id, designator string
	at             contract.AircraftState
	course, kts    float64
}

func ownMover(input contract.Input) mover {
	own := input.World.Ownship
	course := own.HeadingDeg
	if own.GroundTrackKnown {
		course = own.GroundTrackDeg
	}
	return mover{id: input.Flight.ID, designator: own.AircraftType, at: own, course: course, kts: own.GroundspeedKts}
}

func trackMover(track contract.Track) mover {
	return mover{
		id: flightOf(track), designator: track.AircraftType, at: stateAt(track.Position()),
		course: track.GroundTrackDeg, kts: track.GroundspeedKts,
	}
}

// clearIn is in how many seconds this aircraft is clear of the runway, zero or less where it
// is already. False for one not turning off it, one whose length is not known, and one that
// cannot go on past the hold line.
func (m *Module) clearIn(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, aircraft mover) (float64, bool) {
	at := aircraft.at.Position()
	threshold, far, found := ends(on)
	if !found || !at.Usable() || m.sizes == nil || aircraft.kts <= stoppedKts || pastTheEnd(on.runway, aircraft.at) {
		return 0, false
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(aircraft.designator))
	if !known || size.LengthFt <= 0 {
		return 0, false
	}
	start := threshold.Position()
	turned := angleBetween(aircraft.course, start.BearingTo(far.Position()))
	if turned < leavingDeg || turned > 180-leavingDeg {
		return 0, false
	}
	ahead := at.Destination(aircraft.course, stepMeters/metersPerNauticalMile)
	side, off := sideOf(on.runway, ahead), metersFromCentreline(on.runway, at)
	if metersFromCentreline(on.runway, ahead) < off {
		// Still to come over the centreline, and off on the other side.
		side, off = -sideOf(on.runway, at), -off
	}
	// Its position is taken as its middle.
	tail := max(tailClearMeters, size.LengthFt*0.3048/2)
	if !roomToGoOn(surface, on, input, aircraft, side, tail) {
		return 0, false
	}
	across := aircraft.kts * metersPerNauticalMile / 3600 * math.Sin(turned*math.Pi/180)
	return (halfWidthMeters(on.runway) + tail - off) / across, true
}

// roomToGoOn reports nobody in front of an aircraft turning off to this side that would stop
// it before its tail is past the hold line. False where the field publishes no line there.
func roomToGoOn(surface contract.Surface, on pavement, input contract.Input, aircraft mover, side int, tail float64) bool {
	at := aircraft.at.Position()
	nearest, found := float64(heldShortMeters), false
	for _, node := range surface.Nodes {
		position := node.Position()
		if !holdsFor(node, on.runway) || sideOf(on.runway, position) != side {
			continue
		}
		if meters := position.SurfaceMeters(at); meters <= nearest {
			nearest, found = meters, true
		}
	}
	if !found {
		return false
	}
	for _, track := range input.World.Tracks {
		other := track.Position()
		if !track.OnGround || flightOf(track) == aircraft.id || sideOf(on.runway, other) != side {
			continue
		}
		if at.SurfaceMeters(other) <= nearest+tail+roomMeters && angleBetween(aircraft.course, at.BearingTo(other)) < 90 {
			return false
		}
	}
	return true
}

// clearOfIt reports an aircraft turning off that is clear of the runway already.
func (m *Module) clearOfIt(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, aircraft mover) bool {
	seconds, turning := m.clearIn(ctx, surface, on, input, aircraft)
	return turning && seconds <= 0
}

// goesAroundAt is how near the runway an arrival is sent around for this aircraft on it. One
// that will be clear before the arrival is at the threshold gets as long as a clearance can
// still be said: the arrival "does not cross the landing threshold until ... The other
// aircraft has landed and is clear of the runway" (FAA JO 7110.65 3-10-3).
func (m *Module) goesAroundAt(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, track contract.Track) float64 {
	arrival := input.World.Ownship
	if !track.OnGround || arrival.GroundspeedKts <= 0 {
		return goAroundMeters
	}
	seconds, turning := m.clearIn(ctx, surface, on, input, trackMover(track))
	if turning && seconds+clearedInSeconds <= outFrom(on, arrival)/(arrival.GroundspeedKts*metersPerNauticalMile/3600) {
		return lastClearanceMeters
	}
	return goAroundMeters
}

// turnedOff watches an arrival that has given its runway back until it is past the hold
// line, and sends it to Ground from there.
func (m *Module) turnedOff(ctx context.Context, state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: state.TurningOff}, saidRunway(state), "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_landed_on")
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable {
		return rec.Silent("tower_has_no_usable_position")
	}
	if _, rolling := m.rollingOut(ctx, rec, state, surface, on.runway, input.World.Ownship, meters); rolling {
		return rec.Silent(reasonNotPastTheLine)
	}
	rec.Add(eventTurnedOff, struct{}{})
	return m.handOn(ctx, rec, state, input, contract.RoleGround)
}

// reasonNotPastTheLine is an arrival whose runway has gone back, and that is not yet sent on.
const reasonNotPastTheLine = "tower_arrival_not_past_the_hold_line"
