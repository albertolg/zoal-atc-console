package tower

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Two arrivals on one final without the room to land one after the other.
//
// An arrival does not cross the threshold until the one ahead has landed and is
// clear of the runway (FAA JO 7110.65 3-10-3). Each arrival is decided on its
// own, from its own picture, so both could be sent around for each other. The
// runway authority settles which one goes.

const (
	// inTrailMeters is how close behind an arrival still in the air another one
	// cannot land: a mile is half a minute at approach speed, and a landed
	// airliner takes longer than that to leave the runway.
	inTrailMeters = 1852.0
	// inTrailFt is the most two aircraft can differ in height and still be in
	// trail.
	inTrailFt = 1000.0
	// abreastMeters is how near level two arrivals are when neither is taken to
	// be behind. behindMeters is the least one is behind by when the order of
	// their flight IDs would keep it. It is smaller, so that a small
	// disagreement between their two pictures leaves one of them to go.
	abreastMeters = 463.0
	behindMeters  = 185.0
	// establishedDeg is how closely an aircraft flies the final's course when it
	// is on it, and not crossing it to another.
	establishedDeg = 10.0
	// climbingFpm is the climb of an aircraft that is not landing.
	climbingFpm = 500.0
	// longestCoast is the most an aircraft's position is carried forward from
	// when it was last seen.
	longestCoast = 10 * time.Second
	// goAroundHold is how long after one arrival is sent around no other is, on
	// the same final: time for it to leave.
	goAroundHold = time.Minute
	// purposeGoAround is what that hold is for.
	purposeGoAround = "go_around"
)

// noRoomToLand is the arrival this one has no room to land with, when this is
// the one to go around.
//
// It is decided from landingClearanceMeters, where the go-around is still high,
// unless their speeds are opening the gap. From finalMeters it is decided
// however they are flying.
func (m *Module) noRoomToLand(ctx context.Context, state State, input contract.Input, surface contract.Surface, on pavement) (contract.Track, bool) {
	if state.GoAroundIssued || input.World.Ownship.OnGround {
		return contract.Track{}, false
	}
	ownOut, arrivals := arrivalsOn(on, m.landingHere(ctx, surface, on, input))
	if ownOut <= 0 || ownOut > landingClearanceMeters {
		return contract.Track{}, false
	}
	established := onTheFinal(on, input.World.Ownship)
	early := ownOut > finalMeters
	distress := state.Emergency != nil && state.Emergency.Distress
	if early && (!established || distress) {
		return contract.Track{}, false
	}
	for _, arrival := range arrivals {
		track := arrival.track
		out := arrival.out - min(track.Age(input.World.ObservedAt), longestCoast).Seconds()*track.GroundspeedKts*1852/3600
		behind := ownOut - out
		if math.Abs(behind) >= inTrailMeters || track.VerticalSpeedFpm >= climbingFpm ||
			math.Abs(track.AltitudeFtMSL-input.World.Ownship.AltitudeFtMSL) > inTrailFt {
			continue
		}
		if early && (!flyingTheFinal(on, track.GroundTrackDeg) ||
			opening(ownOut, out, input.World.Ownship.GroundspeedKts, track.GroundspeedKts)) {
			continue
		}
		// Level, the later flight ID goes. The other may not be on this frequency
		// to be told, so inside finalMeters whichever is decided first goes.
		level := established && !distress && math.Abs(behind) < abreastMeters &&
			(!early || later(input, track))
		if (behind >= behindMeters || level) && m.goesAroundFor(ctx, input, on, track, behind, early) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// goesAroundFor asks the runway authority whether this arrival may be sent
// around for that one. It may not when that one has just been sent around: the
// final is about to be this one's.
//
// The hold is on the final and not on the runway, so it keeps nobody off the
// pavement.
func (m *Module) goesAroundFor(ctx context.Context, input contract.Input, on pavement, track contract.Track, behind float64, early bool) bool {
	standing, taken, asked := m.holdTheGoAround(ctx, input, on.spoken)
	switch {
	case taken:
		return true
	case !asked:
		// Nothing to settle it with but where they are and their flight IDs.
		return behind >= abreastMeters || later(input, track)
	case standing.FlightID == flightOf(track):
		return false
	default:
		// A third arrival is leaving this final. When it has gone there may be
		// room, except for one already close in and plainly behind.
		return !early && behind >= abreastMeters
	}
}

// later is the order that chooses between two arrivals level with each other.
// Traffic that is not a flight here can be told nothing, so this one goes.
func later(input contract.Input, track contract.Track) bool {
	return track.FlightID == "" || input.Flight.ID > track.FlightID
}

// holdTheGoAround takes, or keeps, the one go-around for spacing at a time on
// the final to end. asked is false where no authority answered.
func (m *Module) holdTheGoAround(ctx context.Context, input contract.Input, end string) (standing contract.RunwayHold, taken, asked bool) {
	if m.runways == nil {
		return contract.RunwayHold{}, false, false
	}
	standing, taken, err := m.runways.Hold(ctx, contract.RunwayHold{
		Facility: input.Station.Facility + " " + purposeGoAround, Runway: end,
		FlightID: input.Flight.ID, Purpose: purposeGoAround,
		Until: input.Since().Add(goAroundHold),
	})
	return standing, taken, err == nil
}

// sendAround sends an arrival around for the one it has no room to land with.
func (m *Module) sendAround(rec *recorder, input contract.Input, runway string, track contract.Track) (contract.Outcome, error) {
	rec.Add(eventGoAroundIssued, goAroundIssued{
		Runway: runway, Reason: "too_close_behind_landing_traffic", Traffic: track.Callsign,
	})
	return rec.instruct(input, contract.CategorySafetyAlert,
		goAroundWords(input.Flight.Callsign, reasonTrafficLanding), goAround())
}

// opening reports that at the speeds they are flying the one behind will have
// the room by the time the one ahead lands. With a speed unknown it may.
func opening(ownOut, out, ownKts, otherKts float64) bool {
	if ownKts <= 0 || otherKts <= 0 {
		return true
	}
	ahead, behind, aheadKts, behindKts := out, ownOut, otherKts, ownKts
	if ownOut < out {
		ahead, behind, aheadKts, behindKts = ownOut, out, ownKts, otherKts
	}
	return behind-ahead*behindKts/aheadKts >= inTrailMeters
}

// onTheFinal is an airborne aircraft lined up to land on this end.
func onTheFinal(on pavement, ownship contract.AircraftState) bool {
	threshold, far, found := ends(on)
	position := ownship.Position()
	if !found || ownship.OnGround || !position.Usable() {
		return false
	}
	thresholdPosition := threshold.Position()
	out := -alongFrom(threshold, thresholdPosition.BearingTo(far.Position()), position)
	across, measurable := offCentreline(on.runway, position)
	course := ownship.HeadingDeg
	if ownship.GroundTrackKnown {
		course = ownship.GroundTrackDeg
	}
	return measurable && out > 0 && out <= landingSequenceMeters && across <= finalLateralMeters &&
		flyingTheFinal(on, course)
}

// flyingTheFinal is a course within establishedDeg of this end's.
func flyingTheFinal(on pavement, course float64) bool {
	threshold, far, found := ends(on)
	if !found {
		return false
	}
	thresholdPosition := threshold.Position()
	landing := thresholdPosition.BearingTo(far.Position())
	return math.Abs(math.Mod(course-landing+540, 360)-180) <= establishedDeg
}
