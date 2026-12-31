package tower

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft ready to cross, and an arrival not yet cleared to land.
//
// A landing clearance holds the runway from landingClearanceMeters, twice as far out as
// an arrival keeps anybody from crossing (finalMeters). So an arrival still far enough out
// for the crossing took the runway in the moment one before it gave it up. When the
// clearance is said is for the controller to choose, so it waits a little, and only for a
// crossing that lacks nothing but the runway.

const (
	// crossingFirstMeters is how near the runway an arrival is before its clearance no
	// longer waits: a mile more than finalMeters, so that one cleared across at the last
	// moment is over before the arrival is at the threshold.
	crossingFirstMeters = 4 * metersPerNauticalMile
	// wayAnswered is how long after the way beyond was first asked for the crossing still
	// counts as ready. Ground answers in a few seconds where the way is free.
	wayAnswered = 20 * time.Second

	recordCrossingReady = "crossing ready"
)

// noteReadyToCross keeps, or ends, the note that this crossing goes as soon as it has the
// runway. crossingRefusal comes to these reasons last, so nothing else is in the way. One
// refused for a departure is not among them: the runway would go to the departures.
func (m *Module) noteReadyToCross(ctx context.Context, input contract.Input, on pavement, crossing Crossing, refused refusal) {
	ready := false
	switch refused.reason {
	case reasonWayGivenBack:
		ready = crossing.Way.WantedSince.IsZero() || input.Since().Sub(crossing.Way.WantedSince) < wayAnswered
	case "runway_held_for_" + purposeArrival, "runway_held_for_" + purposeCrossing:
		ready = true
	}
	if !ready {
		m.forget(ctx, input, recordCrossingReady, on.name)
		return
	}
	m.record(ctx, input, recordCrossingReady, on.name, purposeCrossing, turnLease)
}

// crossingGoesFirst reports an arrival far enough out to be cleared to land after an
// aircraft that is ready to cross. One in an emergency does not wait.
func (m *Module) crossingGoesFirst(ctx context.Context, state State, input contract.Input, on pavement) bool {
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	if !measurable || meters <= crossingFirstMeters || state.Emergency != nil {
		return false
	}
	_, ready := m.recorded(ctx, input, recordCrossingReady, on.name)
	return ready
}
