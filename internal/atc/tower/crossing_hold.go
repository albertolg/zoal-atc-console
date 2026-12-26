package tower

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// An aircraft cleared across a runway that has not started.
//
// The hold on the runway is a lease and the clearance is not, so while the
// crossing stands this position either holds the runway for it or takes the
// clearance back. The hold is taken again once. After that, or when the crossing
// could no longer be given, the crossing is cancelled out loud. The runway goes
// back when the pilot has heard that and is still stopped, and the aircraft is
// cleared again without calling.

// CancelledCrossing is a crossing this position took back.
type CancelledCrossing struct {
	// ID is the transmission that said so, empty while the aircraft is not on
	// this frequency to be told.
	ID string `json:"id,omitempty"`
	contract.Phrase
	// SayAgainAt is when it is said again if nothing reports it played.
	SayAgainAt time.Time `json:"sayAgainAt,omitzero"`
	// Failed is the cockpit reporting it did not play, or nobody there to tell.
	Failed   bool `json:"failed,omitempty"`
	Heard    bool `json:"heard,omitempty"`
	ReadBack bool `json:"readBack,omitempty"`
	// ClearAgainAt is when an aircraft that had the runway and did not go is
	// cleared again unasked. Until then others can have it.
	ClearAgainAt time.Time `json:"clearAgainAt,omitzero"`
}

// awaited is its transmission while that still wants reading back.
func (c *CancelledCrossing) awaited() string {
	if c == nil || c.ReadBack {
		return ""
	}
	return c.ID
}

// crossingRenewed is the runway taken again for a crossing that has not started.
type crossingRenewed struct {
	HoldUntil time.Time `json:"holdUntil"`
	// Moving is an aircraft on its way, which does not use up the one renewal.
	Moving bool `json:"moving,omitempty"`
}

// crossingCancelled is the cancellation as it was said, or is still to be.
type crossingCancelled struct {
	Runway    string            `json:"runway"`
	Reason    string            `json:"reason"`
	HoldUntil time.Time         `json:"holdUntil,omitzero"`
	Cancelled CancelledCrossing `json:"cancelled"`
}

// reasonNotStarted is an aircraft that could have crossed and did not go.
const reasonNotStarted = "not_started"

// crossingNotStarted is a crossing aircraft still short of the runway.
func (m *Module) crossingNotStarted(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement, crossing Crossing) (contract.Outcome, error) {
	moving := input.World.Ownship.GroundspeedKts > stoppedKts
	underWay := moving || crossing.IssuedAt == nil || startedOff(crossing, input.World.Ownship)
	if crossing.Cancelled != nil && !moving && (crossing.Cancelled.Heard || !underWay) {
		return m.cancelling(ctx, rec, input, on, crossing)
	}
	margin := crossingHoldMargin
	if underWay {
		margin = underWayMargin
	}
	if input.Since().Before(crossing.HoldUntil.Add(-margin)) {
		return rec.Silent("tower_crossing_not_started")
	}
	until := input.Since().Add(crossingHold)
	if underWay {
		// On its way, stopped or not, or nothing says it is not. Never cancelled:
		// it could be told as it enters, or stopped where it blocks the taxiway.
		if _, taken, _ := m.take(ctx, input, on, purposeCrossing, crossingHold); taken {
			rec.Add(eventCrossingRenewed, crossingRenewed{HoldUntil: until, Moving: true})
		}
		return rec.Silent("tower_crossing_not_started")
	}
	reason := reasonNotStarted
	if !crossing.Renewed {
		refusal, refused := m.crossingRefusal(ctx, &recorder{}, input, surface, on, crossing)
		if !refused {
			rec.Add(eventCrossingRenewed, crossingRenewed{HoldUntil: until})
			return rec.Silent("tower_crossing_runway_held_again")
		}
		reason = refusal.reason
	}
	return m.cancelCrossing(ctx, rec, input, on, crossing, reason)
}

// crossingSaidLate is how long after its first hold runs out a crossing may still be
// said. One taken back unheard has the runway for two minutes from 45 seconds before
// that, so the words are out while it is still held.
const crossingSaidLate = 30 * time.Second

// saidWhileHeld marks a crossing not to be said once its runway can have gone back
// (Transmission.StaleAt).
func saidWhileHeld(outcome contract.Outcome, holdUntil time.Time) contract.Outcome {
	if outcome.Transmission != nil && !holdUntil.IsZero() {
		outcome.Transmission.StaleAt = holdUntil.Add(crossingSaidLate)
	}
	return outcome
}

// cancelCrossing takes the crossing back. The runway stays held while the pilot
// is told.
func (m *Module) cancelCrossing(ctx context.Context, rec *recorder, input contract.Input, on pavement, crossing Crossing, reason string) (contract.Outcome, error) {
	if _, taken, _ := m.take(ctx, input, on, purposeCrossing, crossingHold); taken {
		crossing.HoldUntil = input.Since().Add(crossingHold)
	} else {
		// The hold ran out between two reports, and the runway is somebody else's.
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: on.name, Reason: "crossing_hold_ran_out"})
	}
	cancelled := CancelledCrossing{}
	if reason == reasonNotStarted {
		cancelled.ClearAgainAt = input.Since().Add(crossingHold)
	}
	return m.sayCancelled(rec, input, crossing, cancelled, reason, readbacks.Cancel(crossing.Issued))
}

// sayCancelled tells the pilot, or records that they are still to be told.
func (*Module) sayCancelled(rec *recorder, input contract.Input, crossing Crossing, cancelled CancelledCrossing, reason string, timers ...contract.TimerChange) (contract.Outcome, error) {
	words := cancelCrossingWords(input.Flight.Callsign, crossing.Runway)
	cancelled.ID, cancelled.Phrase = input.TransmissionID(), contract.PhraseOf(words)
	cancelled.SayAgainAt = input.Since().Add(crossingHold)
	cancelled.Failed, cancelled.Heard, cancelled.ReadBack = false, false, false
	addressable := input.OnFrequency()
	if !addressable {
		cancelled.ID, cancelled.Failed = "", true
	}
	rec.Add(eventCrossingCancelled, crossingCancelled{
		Runway: crossing.Runway, Reason: reason, HoldUntil: crossing.HoldUntil, Cancelled: cancelled,
	})
	if !addressable {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency", timers...)
	}
	return rec.instruct(input, contract.CategoryInstruction, words, stopShort(crossing.Runway), timers...)
}

// cancelling is an aircraft stopped short of the runway whose crossing was
// cancelled. The runway goes back once the pilot has heard it, or once the hold
// kept for telling them has run out with the aircraft still where it was.
func (m *Module) cancelling(ctx context.Context, rec *recorder, input contract.Input, on pavement, crossing Crossing) (contract.Outcome, error) {
	if crossing.Cancelled.Heard || !input.Since().Before(crossing.HoldUntil) {
		if !m.give(ctx, input, on.name) {
			return rec.Silent("tower_runway_release_failed")
		}
		rec.Add(eventRunwayReleased, runwayReleased{Pavement: on.name, Reason: "crossing_cancelled"})
	}
	return m.sayCancelledAgain(rec, input, crossing)
}

// sayCancelledAgain repeats a cancellation that did not play, or that nothing
// has been heard of since.
func (m *Module) sayCancelledAgain(rec *recorder, input contract.Input, crossing Crossing) (contract.Outcome, error) {
	cancelled := *crossing.Cancelled
	if cancelled.Heard || !input.OnFrequency() || (!cancelled.Failed && input.Since().Before(cancelled.SayAgainAt)) {
		return rec.Silent("tower_crossing_cancelled")
	}
	return m.sayCancelled(rec, input, crossing, cancelled, "not_heard")
}

// takenBack reports a crossing given once that does not stand now: cancelled, or
// withdrawn because it was said again and did not play. Either way the pilot may
// have heard it the first time, and go.
func (c *Crossing) takenBack() bool {
	return c != nil && c.Issued == "" && (c.IssuedSide != 0 || c.Cancelled != nil)
}

// heldUncleared reports a crossing refused and never given, from a known place.
func (c *Crossing) heldUncleared() bool {
	return c != nil && c.Issued == "" && c.HeldAt != nil && !c.takenBack()
}

// crossingTakenBack is an aircraft whose crossing was taken back and whose runway
// has gone back with it. One that went all the same, whether or not it heard, is
// worked as the crossing it is. One still waiting is told again until it has heard
// a cancellation. The second return is false for one with nothing more to hear: it
// waits to be cleared again.
func (m *Module) crossingTakenBack(ctx context.Context, state State, input contract.Input) (contract.Outcome, bool, error) {
	rec := &recorder{}
	crossing := *state.Crossing
	surface, on, meters, reason := m.crossingPlace(ctx, input, crossing)
	if reason != "" {
		out, err := rec.Silent(reason)
		return out, true, err
	}
	ownship := input.World.Ownship
	if gone(surface, crossing, on.runway, ownship, meters) {
		out, err := m.followAcross(ctx, rec, state, input, surface, on, meters)
		return out, true, err
	}
	if !crossing.Rounding && meters <= vacatedMeters && pastTheEnd(on.runway, ownship) {
		rec.Add(eventCrossingRounding, crossingRounding{Runway: crossing.Runway})
	}
	if crossing.Cancelled == nil || crossing.Cancelled.Heard {
		if len(rec.Events) == 0 {
			return contract.Outcome{}, false, nil
		}
		out, err := rec.Silent("tower_crossing_cancelled")
		return out, true, err
	}
	if ownship.GroundspeedKts > stoppedKts {
		out, err := rec.Silent("tower_crossing_cancelled")
		return out, true, err
	}
	out, err := m.sayCancelledAgain(rec, input, crossing)
	return out, true, err
}

// crossingPlace is the runway of a crossing and how far from it the aircraft is,
// or why this position cannot say.
func (m *Module) crossingPlace(ctx context.Context, input contract.Input, crossing Crossing) (contract.Surface, pavement, float64, string) {
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return surface, pavement{}, 0, "tower_surface_unavailable"
	}
	on, resolved := runwayFor(surface, State{}, crossing.Runway, "")
	if !resolved {
		return surface, on, 0, "tower_cannot_place_the_runway_it_held_short"
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable {
		return surface, on, 0, "tower_has_no_usable_position"
	}
	return surface, on, meters, ""
}

// wentUncleared reports an aircraft that was told to hold short, never cleared, and
// is now on the other side of the runway or well away from it. Round the end is not
// asked: the line it holds at can be farther from the runway than where it was told.
func wentUncleared(crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	if !crossing.heldUncleared() {
		return false
	}
	there := crossing.HeldAt.point()
	was, measurable := metersFromRunway(runway, stateAt(there))
	if !measurable || was > heldShortMeters {
		return false
	}
	side, now := sideOf(runway, there), sideOf(runway, ownship.Position())
	return (side != 0 && now != 0 && side != now) ||
		(meters > heldShortMeters && meters > was+vacatedMeters)
}

// gone reports an aircraft that is on the runway it was cleared across, or has
// passed it: not one still at the line it was cleared from.
func gone(surface contract.Surface, crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	return meters <= onTheRunwayMeters || passedIt(surface, crossing, runway, ownship, meters)
}

// passedIt reports a crossing aircraft that is over the runway, round the end of
// it, or on at the next one.
func passedIt(surface contract.Surface, crossing Crossing, runway contract.Runway, ownship contract.AircraftState, meters float64) bool {
	return overTheRunway(crossing, runway, ownship) ||
		wentRound(crossing, runway, ownship, meters) || roundAndAway(crossing, runway, ownship) ||
		atItsOwnRunway(surface, crossing, runway, ownship, meters) ||
		atTheNextRunway(surface, crossing, runway, ownship, meters)
}

// followAcross works an aircraft that went after its crossing was taken back. The
// runway is taken for it as soon as it can be, and the crossing is then watched
// like any other. One already clear of the runway needs none of that: its crossing
// is over, whoever has the runway now.
func (m *Module) followAcross(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement, meters float64) (contract.Outcome, error) {
	crossing := *state.Crossing
	if meters > onTheRunwayMeters && acrossAndClear(surface, crossing, on.runway, input.World.Ownship, meters) {
		// Giving it back frees only a hold of this flight's own.
		state.HoldsPavement = on.name
		if crossing.HoldShort != "" {
			return m.keptToDepart(ctx, rec, state, input, crossing)
		}
		return m.released(ctx, rec, state, input, reasonCrossingComplete, contract.RoleGround)
	}
	if _, taken, _ := m.take(ctx, input, on, purposeCrossing, crossingHold); taken {
		rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeCrossing})
		rec.Add(eventCrossingStarted, crossingStarted{Runway: crossing.Runway, Side: crossing.IssuedSide})
	}
	return rec.Silent("tower_cancelled_crossing_under_way")
}

// calledFromAcross is the pilot of such an aircraft calling before a report has
// shown where it is. It is not cleared across the runway behind it, nor told to
// hold short of it. The second return is false for one still at the line.
func (m *Module) calledFromAcross(ctx context.Context, rec *recorder, state State, input contract.Input, judged judgement) (contract.Outcome, bool, error) {
	crossing := *state.Crossing
	surface, on, meters, reason := m.crossingPlace(ctx, input, crossing)
	if reason != "" {
		return contract.Outcome{}, false, nil
	}
	if wentUncleared(crossing, on.runway, input.World.Ownship, meters) {
		crossing.IssuedSide = sideOf(on.runway, crossing.HeldAt.point())
		state.Crossing = &crossing
	} else if !crossing.takenBack() || !gone(surface, crossing, on.runway, input.World.Ownship, meters) {
		return contract.Outcome{}, false, nil
	}
	m.establishContact(rec, state, input)
	out, err := m.followAcross(ctx, rec, state, input, surface, on, meters)
	if err != nil || out.Transmission != nil || judged.Intent == intentReadback {
		return out, true, err
	}
	if out.NoActionReason != "tower_crossing_complete_kept_to_depart" {
		out, err = rec.speak(input, contract.CategoryAdvisory, standByWords(input.Flight.Callsign))
		return out, true, err
	}
	// At the runway it departs from, and this position's to clear.
	state.Crossing, state.HoldsPavement, state.HoldPurpose = nil, "", ""
	state.ExpectedRunway, state.ExpectedIntersection = crossing.HoldShort, crossing.Intersection
	if judged.Intent == intentDepartureRequest {
		out, err = m.departure(ctx, rec, state, input, judged)
	} else {
		out, err = rec.speak(input, contract.CategoryAdvisory, goAheadWords(input.Flight.Callsign))
	}
	return out, true, err
}

// cancellationReadback is the pilot saying the cancellation back.
func (m *Module) cancellationReadback(ctx context.Context, rec *recorder, crossing Crossing, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: crossing.Cancelled.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventCancellationReadBack, transmissionConfirmed{ID: crossing.Cancelled.ID, ReadBack: true})
		return rec.Silent("tower_crossing_cancellation_read_back")
	case readback.Incorrect:
		return m.sayCancelled(rec, input, crossing, *crossing.Cancelled, "readback_incorrect")
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
}
