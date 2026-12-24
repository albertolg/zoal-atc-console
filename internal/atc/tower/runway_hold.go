package tower

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// refuse runs both gates and, when either closes, produces the transmission the
// caller words for it. The second return says whether the runway was refused.
func (m *Module) refuse(ctx context.Context, rec *recorder, input contract.Input, on pavement, purpose string, holdFor time.Duration, words func(reason contract.Words) contract.Words) (contract.Outcome, bool, error) {
	track, busy := m.occupant(ctx, on.runway, input)
	if purpose == purposeArrival {
		// An arrival is separated at the threshold, not now (3-10-6).
		track, busy = m.landingTraffic(ctx, on, input)
	}
	if busy {
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: "occupied", HeldBy: track.Callsign,
		})
		rec.blocker, rec.blockedOn = track.FlightID, on.name
		outcome, err := rec.speak(input, contract.CategoryInstruction, words(reasonTrafficOnRunway))
		return outcome, true, err
	}
	if purpose == purposeArrival {
		// A departure lined up and waiting has the runway next, and nothing
		// lines up in front of an arrival this position has cleared.
		if standing, claimed := m.claimSpot(ctx, input, on.spoken, purposeArrival, holdFor); !claimed {
			rec.Add(eventRunwayRefused, runwayRefused{
				Pavement: on.name, Reason: "line_up_spot_held", HeldBy: standing.FlightID,
			})
			rec.blocker, rec.blockedOn = standing.FlightID, on.name
			outcome, err := rec.speak(input, contract.CategoryInstruction, words(spokenReason(standing.Purpose)))
			return outcome, true, err
		}
	}
	standing, taken, reason := m.take(ctx, input, on, purpose, holdFor)
	if !taken {
		if purpose == purposeArrival {
			m.giveSpot(ctx, input, on.spoken)
		}
		rec.Add(eventRunwayRefused, runwayRefused{
			Pavement: on.name, Reason: reason, HeldBy: standing.FlightID,
		})
		rec.blocker, rec.blockedOn = standing.FlightID, on.name
		var spoken contract.Words
		if standing.FlightID != "" {
			// Somebody has it, and the pilot is told what for. A runway this
			// console merely could not reserve gets no invented traffic.
			spoken = spokenReason(standing.Purpose)
		}
		outcome, err := rec.speak(input, contract.CategoryInstruction, words(spoken))
		return outcome, true, err
	}
	rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purpose})
	return contract.Outcome{}, false, nil
}

// take asks for the runway.
//
// This is the whole of Tower's authority over a piece of pavement, and it is
// asked before anything is said rather than after: a clearance is authority
// that spans time, and between issuing one and the aircraft moving, the runway
// still reads clear to everybody watching. FAA JO 7110.65 3-9-6 and 3-10-3
// separate aircraft on one runway by what the controller issued, not by what
// the radar returns, so the record of it has to exist before the transmission.
func (m *Module) take(ctx context.Context, input contract.Input, on pavement, purpose string, holdFor time.Duration) (contract.RunwayHold, bool, string) {
	if m.runways == nil {
		// A runway this console cannot reserve is a runway it cannot separate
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

// give hands the runway back. A release that fails is not worth telling a pilot
// about: the hold carries its own expiry, so the pavement frees itself.
//
// The line-up spots at both its ends go back with it, where this flight holds
// one: an arrival keeps the spot at its landing end while it holds the
// pavement, and however it lets the runway go — vacated, sent around, its
// session ended — it is no longer in front of anybody waiting there.
func (m *Module) give(ctx context.Context, input contract.Input, pavementName string) bool {
	if m.runways == nil || pavementName == "" {
		return false
	}
	err := m.runways.Release(ctx, input.Station.Facility, pavementName, input.Flight.ID)
	for end := range strings.SplitSeq(pavementName, "/") {
		m.giveSpot(ctx, input, end)
	}
	return err == nil
}

// lineUpSpotHold is how long "line up and wait" keeps the place on the
// runway. It is extended on every report while the aircraft waits, so it runs
// out only for an aircraft nobody is working any more.
const lineUpSpotHold = 3 * time.Minute

// takeSpot reserves the place on the runway at end for this departure to line
// up and wait in. Without an authority there is nothing to reserve, and
// line up and wait is given as it always was.
func (m *Module) takeSpot(ctx context.Context, input contract.Input, end string) (contract.RunwayHold, bool) {
	return m.claimSpot(ctx, input, end, purposeLineUp, lineUpSpotHold)
}

// claimSpot holds the line-up spot at end for this flight, for purpose.
//
// The spot is the runway's queue as well as its waiting place. A departure
// lined up there has the runway next, so everybody else who would use the
// pavement takes the spot first: a departure cleared from a hold line rolls
// through it, and an arrival cleared to land holds it until it is on the
// ground, so nobody is lined up in front of it. Into Van Nuys KOW513 was told
// to line up and wait on 16R and waited eleven and a half minutes while Tower
// cleared N168SW and EJA984 to land and PFT318 for takeoff from another
// hold line: each took the pavement the moment it came free, and the
// aircraft on the runway, which only held its spot, never did.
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
		// An authority that cannot answer is not a second aircraft: the
		// geometry still holds a departure short of one it can see.
		return contract.RunwayHold{}, true
	}
	return standing, taken
}

// giveSpot gives the place on the runway back, when this aircraft has it.
func (m *Module) giveSpot(ctx context.Context, input contract.Input, end string) {
	if spot := contract.LineUpSpot(end); m.runways != nil && spot != "" {
		_ = m.runways.Release(ctx, input.Station.Facility, spot, input.Flight.ID)
	}
}
