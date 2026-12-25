package routing

import (
	"context"
	"time"
)

// DefaultGapTolerance is how long a turn waits for the one before it.
//
// Transcription of different turns finishes concurrently and out of order, so a
// turn arriving before its predecessor is ordinary and worth waiting through. A
// console can also stop after ordering a turn and before publishing it, and
// without a bound on the wait one lost turn would mute a pilot for the rest of
// the flight.
//
// Giving up means the controller hears the pilot out of order, so this is long
// enough that only an actual failure reaches it.
const DefaultGapTolerance = 30 * time.Second

// Released is one turn cleared to reach a controller.
type Released struct {
	FlightID string
	Ordinal  uint64
	Payload  []byte
	// Skipped names the turns given up on to release this one: words the pilot
	// said that the controller never heard, so they are logged.
	Skipped []uint64
}

// Sequencer releases each flight's turns in the order the pilot spoke them.
//
// It holds no lock across transcription. Ordering is imposed afterwards, on
// results that already exist.
type Sequencer interface {
	// Offer parks one completed turn and returns everything now releasable, in
	// ordinal order. A turn already released returns nothing, unless whoever
	// it was released to has not assigned it in time.
	Offer(ctx context.Context, flightID string, ordinal uint64, payload []byte, waitUntil, now time.Time) ([]Released, error)

	// Sweep releases turns whose missing predecessor has run out of time. It is
	// how a flight that has gone quiet behind a failed turn gets unstuck.
	Sweep(ctx context.Context, now time.Time) ([]Released, error)

	// Abandon gives up on one turn that will never arrive and releases whatever
	// was queued behind it, so a turn known to be refused does not make the
	// pilot wait out the tolerance.
	Abandon(ctx context.Context, flightID string, ordinal uint64, now time.Time) ([]Released, error)

	// Assigned says a released turn has reached its controller, or needs
	// none, and returns the next run if nothing earlier is still being
	// carried. A turn released and never assigned is released again, so a
	// console that fails between the two loses the pilot nothing.
	Assigned(ctx context.Context, flightID string, ordinal uint64, now time.Time) ([]Released, error)
}
