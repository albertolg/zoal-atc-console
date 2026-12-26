package ground

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// When the way ahead of a held aircraft is clear.
//
// The question is asked of every position report, and the answer to one report
// is not enough. An aircraft turning ahead leaves the 45 degrees that count as
// ahead for a few seconds and is back in them, and one whose reports have
// stopped has not gone anywhere. Sent on for either, the aircraft was stopped
// again seconds later.
const (
	// clearFor is how long the way has to have been clear. At a simulated O'Hare
	// 34 of 204 aircraft sent on were stopped again within it (docs/ground.md,
	// G111).
	clearFor = 10 * time.Second
	// lastSeenCounts is how old a report still says where an aircraft is, for
	// one already held for it. It is as long as surveillance keeps an aircraft
	// that has stopped reporting, and it ends the hold for one that never
	// reports again.
	lastSeenCounts = 2 * time.Minute
)

// currentEnough reports a target to be counted, given how old a report may be.
// One marked as no longer reporting counts only where old reports do, and only
// where it says when it was seen: nothing would ever end a hold for it
// otherwise.
func currentEnough(track contract.Track, input contract.Input, oldest time.Duration) bool {
	if track.Class == contract.TrackStaleParticipant && (oldest <= trafficFreshness || !track.Observed()) {
		return false
	}
	return !track.Observed() || track.Fresh(input.Since(), oldest)
}

// reportsCount is how old a report may be: an old one keeps a hold, and never
// begins one.
func reportsCount(held bool) time.Duration {
	if held {
		return lastSeenCounts
	}
	return trafficFreshness
}

// longClear reports a way ahead that has been clear for long enough, and
// records when it became so.
func longClear(rec *recorder, state State, input contract.Input) bool {
	if state.ClearSince.IsZero() {
		rec.Add(eventWayClear, wayClear{Since: input.Since()})
		return false
	}
	return input.Since().Sub(state.ClearSince) >= clearFor
}

// notClear records traffic ahead again before the way had been clear for long
// enough. The hold stands, from when it was given where it is for the same
// aircraft, so waiting to be routed round one that never moves takes no longer.
func notClear(rec *recorder, state State, input contract.Input, ahead contract.Track, meters float64, ramp bool) {
	if state.ClearSince.IsZero() {
		return
	}
	since := input.Since()
	if state.SpacingHeld == ahead.ID {
		since = state.SpacingHeldAt
	}
	rec.Add(eventSpacingHeld, spacingHeld{TrackID: ahead.ID, Meters: meters, At: since, Ramp: ramp})
}
