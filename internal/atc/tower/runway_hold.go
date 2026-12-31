package tower

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// refuse asks for the runway and, when it is not available, produces the
// transmission the caller words for it. The second return says whether the
// runway was refused.
func (m *Module) refuse(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement, purpose string, holdFor time.Duration, words func(reason contract.Words) contract.Words) (contract.Outcome, bool, error) {
	track, busy := m.occupant(ctx, on.runway, input)
	if purpose == purposeArrival {
		// An arrival is separated at the threshold, not now (3-10-6).
		track, busy = m.landingTraffic(ctx, surface, on, input)
	}
	if busy {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		rec.blocker, rec.blockedOn = track.FlightID, on.name
		outcome, err := rec.speak(input, contract.CategoryInstruction, words(reasonTrafficOnRunway))
		return outcome, true, err
	}
	if track, unsure := m.notSeenLately(ctx, surface, on, input, purpose); unsure {
		// It may be on the runway or ahead on the final, and may not, so the pilot
		// is told of no traffic.
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reasonNotSeenLately, HeldBy: track.Callsign,
		})
		outcome, err := rec.speak(input, contract.CategoryInstruction, words(nil))
		return outcome, true, err
	}
	if purpose == purposeArrival {
		if standing, free := m.intersectionsToLand(ctx, input, surface, on); !free {
			rec.Add(eventRunwayRefused, runwayRefused{
				Pavement: on.name, Reason: "crossing_runway_in_use", HeldBy: standing.FlightID,
			})
			rec.blocker, rec.blockedOn = standing.FlightID, standing.Runway
			var spoken contract.Words
			if standing.FlightID != "" {
				spoken = spokenReason(standing.Purpose)
			}
			outcome, err := rec.speak(input, contract.CategoryInstruction, words(spoken))
			return outcome, true, err
		}
		// A departure lined up and waiting has the runway next, and nothing
		// lines up in front of an arrival this position has cleared.
		if standing, claimed := m.claimSpot(ctx, input, on.spoken, purposeArrival, holdFor); !claimed {
			rec.Add(eventRunwayRefused, runwayRefused{
				Pavement: on.name, Reason: "line_up_spot_held", HeldBy: standing.FlightID,
			})
			rec.blocker, rec.blockedOn = standing.FlightID, on.name
			m.giveIntersections(ctx, input, surface, on)
			outcome, err := rec.speak(input, contract.CategoryInstruction, words(spokenReason(standing.Purpose)))
			return outcome, true, err
		}
	}
	standing, taken, reason := m.take(ctx, input, on, purpose, holdFor)
	if !taken {
		if purpose == purposeArrival {
			m.giveSpot(ctx, input, on.spoken)
			m.giveIntersections(ctx, input, surface, on)
		}
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reason, HeldBy: standing.FlightID,
		})
		rec.blocker, rec.blockedOn = standing.FlightID, on.name
		var spoken contract.Words
		if standing.FlightID != "" {
			// Somebody has it, and the pilot is told what for. A runway that
			// could not be reserved for another reason gets no invented
			// traffic.
			spoken = spokenReason(standing.Purpose)
		}
		outcome, err := rec.speak(input, contract.CategoryInstruction, words(spoken))
		return outcome, true, err
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purpose})
	return contract.Outcome{}, false, nil
}

// take asks for the runway. It is called before a clearance is said, not after:
// between the clearance and the aircraft moving, the runway still looks clear.
// FAA JO 7110.65 3-9-6 and 3-10-3 separate aircraft on one runway by what the
// controller issued, so the record must exist before the transmission.
func (m *Module) take(ctx context.Context, input contract.Input, on pavement, purpose string, holdFor time.Duration) (contract.RunwayHold, bool, string) {
	if m.runways == nil {
		// A runway this console cannot reserve is one it cannot separate
		// anybody on.
		return contract.RunwayHold{}, false, "no_runway_authority"
	}
	standing, taken, err := m.runways.Hold(ctx, contract.RunwayHold{
		Facility: input.Station.Facility, Runway: on.name,
		FlightID: input.Flight.ID, Purpose: purpose,
		Until: input.Since().Add(holdFor),
	})
	if err != nil {
		return contract.RunwayHold{}, false, "runway_authority_unavailable"
	}
	if !taken {
		return standing, false, "runway_held_for_" + standing.Purpose
	}
	return standing, true, ""
}

// give hands the runway back. A release that fails needs no transmission: the
// hold carries its own expiry, so the pavement frees itself.
//
// The intersections on it go back too (crossing_runways.go).
//
// The line-up spots at both its ends go back with it, where this flight holds
// one. An arrival keeps the spot at its landing end while it holds the
// pavement, and is no longer in front of anybody once it lets the runway go.
func (m *Module) give(ctx context.Context, input contract.Input, pavementName string) bool {
	if m.runways == nil || pavementName == "" {
		return false
	}
	err := m.runways.Release(ctx, input.Station.Facility, pavementName, input.Flight.ID)
	if surface, issue := m.field(ctx, input); issue == "" {
		if on, resolved := runwayFor(surface, State{}, pavementName, ""); resolved {
			m.giveIntersections(ctx, input, surface, on)
		}
	}
	for end := range strings.SplitSeq(pavementName, "/") {
		m.giveSpot(ctx, input, end)
		m.forget(ctx, input, recordDeparting, end)
	}
	return err == nil
}

// lineUpSpotHold is how long "line up and wait" keeps the place on the
// runway. It is extended on every report while the aircraft waits, so it runs
// out only for an aircraft nobody is working any more.
const lineUpSpotHold = 3 * time.Minute

// takeSpot reserves the place on the runway at end for this departure to line
// up and wait in. Without an authority there is nothing to reserve, and it
// always succeeds.
func (m *Module) takeSpot(ctx context.Context, input contract.Input, end string) (contract.RunwayHold, bool) {
	return m.claimSpot(ctx, input, end, purposeLineUp, lineUpSpotHold)
}

// claimSpot holds the line-up spot at end for this flight, for purpose.
//
// The spot is the runway's queue as well as its waiting place. A departure
// lined up there has the runway next, so everybody else who would use the
// pavement takes the spot first: a departure cleared from a hold line rolls
// through it, and an arrival cleared to land holds it until it is on the
// ground. Without that, other aircraft could keep taking the pavement as it
// came free while the one lined up, which holds only its spot, waited.
func (m *Module) claimSpot(ctx context.Context, input contract.Input, end, purpose string, holdFor time.Duration) (contract.RunwayHold, bool) {
	spot := contract.LineUpSpot(end)
	if m.runways == nil || spot == "" {
		return contract.RunwayHold{}, true
	}
	standing, taken, err := m.runways.Hold(ctx, contract.RunwayHold{
		Facility: input.Station.Facility, Runway: spot,
		FlightID: input.Flight.ID, Purpose: purpose,
		Until: input.Since().Add(holdFor),
	})
	if err != nil {
		// An authority that cannot answer is not a second aircraft. The traffic
		// checks still hold a departure short of one Tower can see.
		return contract.RunwayHold{}, true
	}
	return standing, taken
}

// spotUntilEntered keeps the line-up spot for a departure cleared for takeoff
// from its hold line, until it is on the pavement. Cleared is not gone: it still
// has to go through the spot, and a departure lined up from another entry
// meanwhile would meet it there. Once it is on the runway it can be seen
// (occupant), and the next departure may line up behind it.
func (m *Module) spotUntilEntered(ctx context.Context, input contract.Input, on pavement, meters float64) {
	if meters <= halfWidthMeters(on.runway) {
		m.giveSpot(ctx, input, on.spoken)
		return
	}
	m.takeSpot(ctx, input, on.spoken)
}

// giveSpot gives the place on the runway back, when this aircraft has it.
func (m *Module) giveSpot(ctx context.Context, input contract.Input, end string) {
	if spot := contract.LineUpSpot(end); m.runways != nil && spot != "" {
		_ = m.runways.Release(ctx, input.Station.Facility, spot, input.Flight.ID)
	}
}
