package tower

import (
	"context"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A clearance onto a runway that nothing has said was heard or not.
//
// The cockpit reports each transmission as played or not played. A console that is
// killed, a lost connection or a lost report leaves neither, and the clearance is
// then unknown: the pilot may be about to roll on it, or may be waiting for it. So
// the runway is kept for as long as that lasts, and a clearance is said again, or
// taken back out loud, only to an aircraft that has stopped.

const (
	// clearanceSayable is how long a clearance waiting for its channel can still be
	// said (Transmission.StaleAt). Of 4,130 instructions in 18 recorded flights the
	// longest wait was 139 seconds.
	clearanceSayable = 4 * time.Minute
	// resultDue is how long this position waits to be told what became of one. It is
	// longer, so that one said again is never followed by the first, still in line,
	// and so that one said at the last moment is not said again for a late result.
	resultDue = clearanceSayable + lateResult
)

// maxRepeatsShort is how often a departure still short of the runway is given its
// clearance again. After that it is taken back, so that others get the runway.
const maxRepeatsShort = 1

// eventClearanceUnresolved is a clearance that was not said this time, and that the
// pilot may have heard before or can be given again at once.
const eventClearanceUnresolved = "tower.clearance_unresolved"

// resultOverdue reports a clearance whose result has not come in resultDue.
func (c *Clearance) resultOverdue(at time.Time) bool {
	return c != nil && !c.Heard && (c.Unresolved || !at.Before(c.SaidAt.Add(resultDue)))
}

// earlierPlayed is a clearance said again whose earlier transmission turns out to have
// played: the pilot has it, and what becomes of the later one changes nothing. The
// second return is false for any other result.
func (r *recorder) earlierPlayed(input contract.Input, clearance *Clearance, result contract.DeliveryResult) (contract.Outcome, bool, error) {
	if clearance == nil || clearance.Heard || !result.Delivered || !slices.Contains(clearance.Earlier, result.TransmissionID) {
		return contract.Outcome{}, false, nil
	}
	r.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: clearance.ID})
	out, err := r.Silent("tower_clearance_delivered", readbacks.Arm(clearance.ID, input.Since()))
	return out, true, err
}

// giveClearance records a clearance onto a runway and says it.
func (r *recorder) giveClearance(input contract.Input, clearance Clearance) (contract.Outcome, error) {
	clearance.SaidAt = input.Since()
	r.Add(eventClearanceIssued, clearanceIssued{Clearance: clearance})
	outcome, err := r.instruct(input, contract.CategoryClearance, clearance.Words(), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
	if outcome.Transmission != nil {
		outcome.Transmission.OwedSince = clearance.OwedSince
	}
	return outcome, err
}

// giveAgain says a clearance again because nothing says it was heard. It keeps the
// first one's place in line.
func (r *recorder) giveAgain(input contract.Input, clearance Clearance, words contract.Words) (contract.Outcome, error) {
	if clearance.OwedSince.IsZero() {
		clearance.OwedSince = clearance.SaidAt
	}
	clearance.Earlier = append(slices.Clone(clearance.Earlier), clearance.ID)
	clearance.ID, clearance.Phrase = input.TransmissionID(), contract.PhraseOf(words)
	clearance.Reminders, clearance.Overdue, clearance.Unresolved = 0, 0, false
	clearance.Repeats++
	return r.giveClearance(input, clearance)
}

// takeoffUnresolved is a departure on the ground with a takeoff clearance that
// nothing says was heard. The runway stays its own meanwhile. The second return is
// false while there is nothing to say or do about it.
func (m *Module) takeoffUnresolved(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement, meters float64) (contract.Outcome, bool, error) {
	standing := *state.Clearance
	_, taken, _ := m.take(ctx, input, on, purposeDeparture, departureHold)
	if !standing.resultOverdue(input.Since()) || input.World.Ownship.GroundspeedKts > stoppedKts {
		return contract.Outcome{}, false, nil
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	possible := taken && input.OnFrequency() && m.takeoffStillPossible(ctx, surface, on, input, initial)
	if meters > onTheRunwayMeters {
		if _, stuck := stuckBehind(surface, on, input); stuck || !possible || standing.Repeats >= maxRepeatsShort {
			out, err := takeBackUnresolved(rec, input, on, standing)
			return out, true, err
		}
	} else if !possible {
		return contract.Outcome{}, false, nil
	}
	m.spotUntilEntered(ctx, input, on, meters)
	standing.Initial = initial
	out, err := rec.giveAgain(input, standing,
		takeoffWords(input.Flight.Callsign, departingFrom(state, on), m.wind(ctx, input), initial))
	return out, true, err
}

// takeoffStillPossible asks again what a takeoff clearance needs, for an aircraft
// that has the runway already.
func (m *Module) takeoffStillPossible(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, initial initialHeading) bool {
	inTheWay := func() (contract.Track, bool) { return m.occupant(ctx, on.runway, input) }
	if meters, _ := metersFromRunway(on.runway, input.World.Ownship); meters <= onTheRunwayMeters {
		inTheWay = func() (contract.Track, bool) { return m.occupantAhead(ctx, on, input) }
	}
	if _, busy := inTheWay(); busy {
		return false
	}
	if _, _, inbound := departureFinal(on, m.departingHere(ctx, surface, on, input)); inbound {
		return false
	}
	if _, behind := m.wakeAhead(ctx, input, on, initial); behind {
		return false
	}
	_, unsure := m.notSeenLately(ctx, surface, on, input, purposeDeparture)
	return !unsure
}

// lineUpUnresolved is the same for an aircraft told to line up and wait, which has
// the line-up spot and not the runway.
func (m *Module) lineUpUnresolved(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement) (contract.Outcome, error) {
	waiting := *state.Clearance
	_, spot := m.takeSpot(ctx, input, waiting.Runway)
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !waiting.resultOverdue(input.Since()) || !measurable || input.World.Ownship.GroundspeedKts > stoppedKts {
		return rec.Silent("tower_line_up_not_read_back")
	}
	possible := spot && input.OnFrequency()
	if meters > onTheRunwayMeters {
		_, stuck := stuckBehind(surface, on, input)
		_, _, inbound := arrivalToDepartureEnd(on, m.departingHere(ctx, surface, on, input), landingClearanceMeters)
		_, unsure := m.notSeenLately(ctx, surface, on, input, purposeLineUp)
		if stuck || inbound || unsure || !possible || waiting.Repeats >= maxRepeatsShort {
			return takeBackUnresolved(rec, input, on, waiting)
		}
	} else if !possible {
		return rec.Silent("tower_line_up_not_read_back")
	}
	return rec.giveAgain(input, waiting, lineUpWords(input.Flight.Callsign, departingFrom(state, on)))
}

// takeBackUnresolved cancels the clearance of a departure stopped short of the
// runway, as for one stopped behind another (departure_cancelled.go). It is not
// cleared again by itself until it has heard that.
func takeBackUnresolved(rec *recorder, input contract.Input, on pavement, clearance Clearance) (contract.Outcome, error) {
	return sayDepartureCancelled(rec, input, on.spoken, on.name, "", CancelledDeparture{
		Kind: clearance.Kind, HoldUntil: input.Since().Add(departureCancelledHold), Unresolved: true,
	}, readbacks.Cancel(clearance.ID))
}

// landingUnresolved says the landing clearance again to an arrival that has not
// landed. The second return is false where there is nothing to say again, or the
// runway is not free for it now.
func (m *Module) landingUnresolved(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement) (contract.Outcome, bool, error) {
	standing := state.Clearance
	if standing == nil || !standing.Kind.Arrival() || !standing.resultOverdue(input.Since()) || !input.OnFrequency() {
		return contract.Outcome{}, false, nil
	}
	if _, busy := m.landingTraffic(ctx, on, input); busy {
		return contract.Outcome{}, false, nil
	}
	if _, unsure := m.notSeenLately(ctx, surface, on, input, purposeArrival); unsure {
		return contract.Outcome{}, false, nil
	}
	if _, taken, _ := m.take(ctx, input, on, purposeArrival, arrivalHold); !taken {
		return contract.Outcome{}, false, nil
	}
	out, err := rec.giveAgain(input, *standing,
		landingWords(input.Flight.Callsign, standing.Runway, m.wind(ctx, input), standing.Kind))
	return out, true, err
}
