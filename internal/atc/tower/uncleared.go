package tower

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival at the threshold without a landing clearance.
//
// One told to continue does not land without a clearance, and nobody else can give it
// one. Where its runway cannot be had by goAroundMeters it is sent around, whatever
// keeps the runway from it. An aircraft on its way off the runway, or traffic that may
// be seen again, gets a little longer: landing late is better than going around.

// lastClearanceMeters is where a landing clearance can still be said and used: three
// quarters of a mile, some 230 feet up. In the recorded flights one cleared there landed
// and four cleared nearer went around before they had heard it.
const lastClearanceMeters = 0.75 * 1852

// blocked is what keeps the runway from an arrival told to continue.
type blocked struct {
	// silent is why nothing is said yet, and reason why it is sent around.
	silent, reason string
	traffic        string
	words          contract.Words
	// passing is a runway that may still come free in time.
	passing bool
}

// keptFrom is a runway, or the place at its end, held by another aircraft. With
// nothing standing the authority did not answer, and it may yet.
func keptFrom(input contract.Input, on pavement, standing contract.RunwayHold, silent, reason string) blocked {
	by := blocked{silent: silent, reason: reason, traffic: standing.FlightID, passing: standing.FlightID == ""}
	if standing.FlightID == "" {
		return by
	}
	by.words = spokenReason(standing.Purpose)
	for _, track := range input.World.Tracks {
		if flightOf(track) == standing.FlightID {
			by.traffic, by.passing = track.Callsign, clearing(on, track)
		}
	}
	return by
}

// clearing is an aircraft leaving the runway behind: airborne, or on the ground and
// moving away from it. One on the pavement is landingTraffic's.
func clearing(on pavement, track contract.Track) bool {
	if !track.OnGround {
		return true
	}
	at := track.Position()
	now, measurable := metersFromRunway(on.runway, stateAt(at))
	next, _ := metersFromRunway(on.runway, stateAt(at.Ahead(track.GroundTrackDeg, track.GroundspeedKts, time.Second)))
	return measurable && track.Motion == contract.MotionMoving && next > now
}

// uncleared keeps an arrival on "continue", or sends it around when it is too near its
// threshold to go on without a clearance. An emergency is not sent around, and
// neither is one that is not on the final: near the runway on a downwind it is not
// landing yet. One sent around before has been told to continue since, on another
// approach.
func (m *Module) uncleared(rec *recorder, state State, input contract.Input, on pavement, by blocked) (contract.Outcome, error) {
	limit := float64(goAroundMeters)
	if by.passing {
		limit = lastClearanceMeters
	}
	if state.Emergency != nil || !shortFinal(on, input.World.Ownship, limit) {
		return rec.Silent(by.silent)
	}
	rec.Add(eventGoAroundIssued, goAroundIssued{Runway: on.spoken, Reason: by.reason, Traffic: by.traffic})
	return rec.instruct(input, contract.CategorySafetyAlert,
		goAroundWords(input.Flight.Callsign, by.words), goAround())
}

// landingAheadStays reports an arrival ahead that will still be landing: not one
// climbing away, or just sent around. Asking for the go-around on this final takes it,
// so two arrivals level with each other do not both go.
func (m *Module) landingAheadStays(ctx context.Context, state State, input contract.Input, on pavement, track contract.Track) bool {
	if state.Emergency != nil || track.VerticalSpeedFpm >= climbingFpm || !shortFinal(on, input.World.Ownship, goAroundMeters) {
		return false
	}
	_, taken, asked := m.holdTheGoAround(ctx, input, on.spoken)
	return taken || !asked
}

// shortFinal is an aircraft lined up to land on this end within meters of its threshold.
func shortFinal(on pavement, ownship contract.AircraftState, meters float64) bool {
	threshold, far, found := ends(on)
	off, measurable := offCentreline(on.runway, ownship.Position())
	if !found || !measurable || ownship.OnGround {
		return false
	}
	course := ownship.HeadingDeg
	if ownship.GroundTrackKnown {
		course = ownship.GroundTrackDeg
	}
	start := threshold.Position()
	landing := start.BearingTo(far.Position())
	out := -alongFrom(threshold, landing, ownship.Position())
	return out > 0 && out <= meters && math.Abs(off) <= finalLateralMeters && angleBetween(course, landing) <= finalAlignedDeg
}
