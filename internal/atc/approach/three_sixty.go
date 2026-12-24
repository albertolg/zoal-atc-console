package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The three-sixty, when the extension has not been enough.
//
// An arrival too high to be turned onto final is extended — sent out on its
// own side of the final course and brought back when it can make the
// glidepath — and that is how a controller normally gives an aircraft the
// miles to lose height in (A18). When the extensions are spent and the
// aircraft is still too high, what is left is a turn where it is: "make left
// three-sixty" (FAA JO 7110.65 3-8-2), a two-minute orbit in which it comes
// down a few thousand feet. It is flown only if traffic allows, because a
// circle is airspace the aircraft occupies that a straight vector is not; with
// traffic there, the aircraft is turned in as before (A23). "Expedite descent"
// is not this position's answer here: it is not always possible or safe for
// the aircraft, and it is not to be used in lieu of giving it the room
// (4-5-7). It is said once, at check-in, to an arrival handed over far above
// the profile to its runway (A78, lateForProfile).

const (
	// orbitWindow is a three-sixty at standard rate, three degrees a second,
	// and the roll-out.
	orbitWindow = 150 * time.Second
	// orbitClearNM and orbitClearFt are the room the turn needs: nobody else
	// within five miles and a thousand feet and a half of where it is flown.
	orbitClearNM = 5.0
	orbitClearFt = 1500.0
	// orbitRadiusNM is where the middle of the turn is, beside the aircraft.
	orbitRadiusNM = 1.5
)

// threeSixty orbits an arrival still too high to turn in, once, where traffic
// allows it.
func (m *Module) threeSixty(ctx context.Context, rec *recorder, state State, input contract.Input, f final) (contract.Outcome, bool, error) {
	if state.Vectoring == nil || state.Vectoring.Orbited || !orbitClear(input) {
		return contract.Outcome{}, false, nil
	}
	ownship := input.World.Ownship
	direction := f.orbitAway(ownship)
	assigned, known := assignedLevel(state)
	if needed := m.lowestOver(ctx, input, orbitPoints(ownship, direction)); known && !m.clears(ctx, input, assigned, needed) ||
		ownship.AltitudeFtMSL < float64(needed-100) {
		// Not over the ground round the turn, which it comes down through.
		return contract.Outcome{}, false, nil
	}
	assignment := Assignment{
		ID: input.TransmissionID(), At: input.Since(), Orbit: true,
		HeadingDeg: f.assignedHeading(ownship.HeadingDeg), HeadingTrueDeg: ownship.HeadingDeg,
	}
	if state.Assigned != nil {
		assignment.AltitudeFt = state.Assigned.AltitudeFt
	}
	assignment.Phrase = contract.PhraseOf(address(input.Flight.Callsign, line("three_sixty_"+direction)))
	rec.Add(eventVectorsAmended, vectorsAmended{Orbit: true})
	rec.Add(eventAltitudeIssued, altitudeIssued{Assignment: assignment})
	outcome, err := rec.instruct(input, contract.CategoryInstruction, assignment.Words(), nil,
		readbacks.Arm(assignment.ID, input.Since()))
	return outcome, true, err
}

// orbitPoints is the circle a three-sixty flies.
func orbitPoints(ownship contract.AircraftState, direction string) []geo.Point {
	beside := 90.0
	if direction == "left" {
		beside = -90
	}
	ownshipPosition := ownship.Position()
	middle := ownshipPosition.Ahead(ownship.HeadingDeg+beside, orbitRadiusNM, time.Hour)
	var points []geo.Point
	for bearing := 0.0; bearing < 360; bearing += 45 {
		points = append(points, middle.Ahead(bearing, orbitRadiusNM, time.Hour))
	}
	return points
}

// orbitClear reports nobody airborne within the room a three-sixty needs.
func orbitClear(input contract.Input) bool {
	ownship := input.World.Ownship
	for _, track := range input.World.Tracks {
		if track.OnGround {
			continue
		}
		if math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL) >= orbitClearFt {
			continue
		}
		ownshipPosition := ownship.Position()
		if ownshipPosition.DistanceNM(track.Position()) < orbitClearNM {
			return false
		}
	}
	return true
}

// orbitAway is the way to turn so the circle is flown on the far side of the
// aircraft from the final course rather than across it.
func (f *final) orbitAway(ownship contract.AircraftState) string {
	side := func(offsetDeg float64) float64 {
		here := ownship.Position()
		there := here.Ahead(math.Mod(ownship.HeadingDeg+offsetDeg+360, 360), orbitRadiusNM*60, time.Minute)
		_, left := f.position(there.LatitudeDeg, there.LongitudeDeg)
		return math.Abs(left)
	}
	if side(-90) >= side(90) {
		return "left"
	}
	return "right"
}
