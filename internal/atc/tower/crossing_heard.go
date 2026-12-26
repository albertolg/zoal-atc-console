package tower

import (
	"context"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whether the pilot has heard that they may cross.
//
// The words can wait a long time for the channel, and longer in the cockpit. Until
// their result comes the pilot may be about to go on them or may never have been told
// anything, so the runway is kept, and an aircraft standing still is not one that did
// not go. Its time to go counts from when it heard.

// crossingResultDue is how long after a crossing is given its result is waited for:
// the time in which it may be said (saidWhileHeld), and then for a late result.
const crossingResultDue = crossingHold + crossingSaidLate + lateResult

const (
	// eventCrossingRepeated is the crossing said again in another transmission.
	eventCrossingRepeated = "tower.crossing_repeated"
	// eventCrossingResult is what became of one transmission of a crossing, one taken
	// back since included.
	eventCrossingResult = "tower.crossing_result"
)

type crossingRepeated struct {
	ID string `json:"id"`
}

type crossingResult struct {
	ID     string `json:"id"`
	Played bool   `json:"played"`
}

// saidBy reports whether a transmission said this crossing.
func (c *Crossing) saidBy(id string) bool {
	return id != "" && (c.Issued == id || slices.Contains(c.Awaiting, id))
}

// resultAwaited reports a crossing nothing is known of yet, and too soon to give up on.
func (c *Crossing) resultAwaited(at time.Time) bool {
	return !c.Heard && !c.SaidAt.IsZero() && at.Before(c.SaidAt.Add(crossingResultDue))
}

// resultOverdue reports a crossing that nothing will be known of any more.
func (c *Crossing) resultOverdue(at time.Time) bool {
	return !c.Heard && !c.SaidAt.IsZero() && !c.resultAwaited(at)
}

// result is what became of one transmission of it. One taken back meanwhile was never
// given at all if none of them played.
func (c *Crossing) result(id string, played bool) {
	c.Awaiting = without(c.Awaiting, id)
	switch cancelled := c.Cancelled; {
	case cancelled == nil:
	case played:
		cancelled.ClearanceHeard, cancelled.NeverCleared = true, false
	case len(c.Awaiting) == 0 && !cancelled.ClearanceHeard:
		cancelled.NeverCleared = true
	}
}

// crossingDelivered is what became of a crossing on the radio, or of its cancellation.
// The second return is false for the result of any other transmission.
func (m *Module) crossingDelivered(ctx context.Context, rec *recorder, state State, input contract.Input, result contract.DeliveryResult) (contract.Outcome, bool, error) {
	crossing := state.Crossing
	if crossing == nil {
		return contract.Outcome{}, false, nil
	}
	if cancelled := crossing.Cancelled; cancelled != nil && cancelled.saidBy(result.TransmissionID) {
		// The runway goes back on the next report that shows the aircraft still
		// stopped, not here: it may have moved before it heard this.
		kind, reason := eventCancellationHeard, "tower_crossing_cancellation_delivered"
		if !result.Delivered {
			kind, reason = eventCancellationUnheard, "tower_crossing_cancellation_not_delivered"
		}
		rec.Add(kind, transmissionConfirmed{ID: result.TransmissionID})
		out, err := rec.Silent(reason)
		return out, true, err
	}
	if !crossing.saidBy(result.TransmissionID) {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventCrossingResult, crossingResult{ID: result.TransmissionID, Played: result.Delivered})
	out, err := m.crossingResultActedOn(ctx, rec, state, input, result)
	return out, true, err
}

func (m *Module) crossingResultActedOn(ctx context.Context, rec *recorder, state State, input contract.Input, result contract.DeliveryResult) (contract.Outcome, error) {
	crossing := *state.Crossing
	if crossing.Issued == "" {
		// Taken back since. The next report decides about the runway.
		return rec.Silent("tower_cancelled_crossing_result")
	}
	if result.Delivered {
		m.crossingHeard(ctx, rec, state, input)
		rec.Add(eventTransmissionConfirmed, transmissionConfirmed{ID: crossing.Issued})
		return rec.Silent("tower_crossing_delivered", playedAwaitingReadback(state, result, input.Since())...)
	}
	if crossing.Heard || len(without(crossing.Awaiting, result.TransmissionID)) > 0 {
		return rec.Silent("tower_crossing_may_have_been_heard")
	}
	// A crossing the pilot never heard is withdrawn and its runway released, because
	// the aircraft is still at the hold line.
	rec.Add(eventCrossingWithdrawn, crossingWithdrawn{Runway: crossing.Runway, Reason: result.Reason})
	if state.HoldsPavement != "" && m.give(ctx, input, state.HoldsPavement) {
		rec.Add(eventRunwayReleased, runwayReleased{
			Pavement: state.HoldsPavement, Reason: "crossing_not_delivered",
		})
	}
	return rec.Silent("tower_crossing_not_delivered", readbacks.Cancel(crossing.Issued))
}

// crossingHeard gives a pilot who has just heard the crossing the whole time to go. A
// runway that cannot be held any longer is found out by the next report.
func (m *Module) crossingHeard(ctx context.Context, rec *recorder, state State, input contract.Input) {
	if state.Crossing.Heard || state.HoldsPavement == "" {
		return
	}
	if _, taken, _ := m.take(ctx, input, pavement{name: state.HoldsPavement}, purposeCrossing, crossingHold); taken {
		rec.Add(eventCrossingRenewed, crossingRenewed{HoldUntil: input.Since().Add(crossingHold), Free: true})
	}
}
