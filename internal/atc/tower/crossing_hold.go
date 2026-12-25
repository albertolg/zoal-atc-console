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
	if crossing.Cancelled != nil && !moving {
		return m.cancelling(ctx, rec, input, on, crossing)
	}
	if input.Since().Before(crossing.HoldUntil.Add(-crossingHoldMargin)) {
		return rec.Silent("tower_crossing_not_started")
	}
	until := input.Since().Add(crossingHold)
	if moving {
		// On its way, and never cancelled: it could be told as it enters.
		if _, taken, _ := m.take(ctx, input, on, purposeCrossing, crossingHold); taken {
			rec.Add(eventCrossingRenewed, crossingRenewed{HoldUntil: until, Moving: true})
		}
		return rec.Silent("tower_crossing_not_started")
	}
	reason := reasonNotStarted
	if !crossing.Renewed {
		refusal, refused := m.crossingRefusal(ctx, &recorder{}, input, surface, on)
		if !refused {
			rec.Add(eventCrossingRenewed, crossingRenewed{HoldUntil: until})
			return rec.Silent("tower_crossing_runway_held_again")
		}
		reason = refusal.reason
	}
	return m.cancelCrossing(ctx, rec, input, on, crossing, reason)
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
	return rec.instruct(input, contract.CategoryInstruction, words, cancelledCrossing(crossing.Runway), timers...)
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

// unheardCancellation is an aircraft whose runway has gone back and which has not
// heard that its crossing is cancelled. It is told again. Seen on the runway or
// over it, it is crossing on the clearance it had: the runway is taken for it as
// soon as it can be, and the crossing is watched to its end.
func (m *Module) unheardCancellation(ctx context.Context, input contract.Input, crossing Crossing) (contract.Outcome, error) {
	rec := &recorder{}
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return rec.Silent("tower_surface_unavailable")
	}
	on, resolved := runwayFor(surface, State{}, crossing.Runway, "")
	if !resolved {
		return rec.Silent("tower_cannot_place_the_runway_it_held_short")
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable {
		return rec.Silent("tower_has_no_usable_position")
	}
	if meters <= onTheRunwayMeters || overTheRunway(crossing, on.runway, input.World.Ownship) {
		if _, taken, _ := m.take(ctx, input, on, purposeCrossing, crossingHold); taken {
			rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeCrossing})
			rec.Add(eventCrossingStarted, crossingStarted{Runway: crossing.Runway})
		}
		return rec.Silent("tower_cancelled_crossing_under_way")
	}
	if input.World.Ownship.GroundspeedKts > stoppedKts {
		return rec.Silent("tower_crossing_cancelled")
	}
	return m.sayCancelledAgain(rec, input, crossing)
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
