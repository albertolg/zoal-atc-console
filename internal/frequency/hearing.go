package frequency

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Hearings is who on a channel has yet to hear one thing said on it (#1135).
//
// The console decides in milliseconds and a cockpit speaks in seconds, one
// transmission after another. On a busy channel a real pilot's speech fell
// tens of seconds behind the words, and an AI aircraft that acted on what it
// was told — or a controller that answered what an AI pilot called — did so
// before the real pilot on the frequency had heard either. Nothing an AI
// aircraft hears or says counts until every real pilot listening has heard it
// too.
//
// A listener is owed until its cockpit says the words have played, or it stops
// being able to hear them: a pilot who disconnects or retunes is nobody to
// wait for. The record lapses on its own, so a cockpit that never answers
// blocks nobody for longer than it lives.
type Hearings interface {
	// Expect records that each listener is to hear id, said on channel at
	// site, for at most lasts.
	Expect(ctx context.Context, id string, channel contract.FrequencyHz, site Site, listeners []string, lasts time.Duration) error
	// Heard says one listener has heard id, or will not.
	Heard(ctx context.Context, id, listener string) error
	// Owed is the listeners still to hear id; none once it has lapsed.
	Owed(ctx context.Context, id string) ([]string, error)
	// OwedOn is everything said on channel in range of site that somebody
	// still owes, by id, with who owes it (#1138).
	OwedOn(ctx context.Context, channel contract.FrequencyHz, site Site) (map[string][]string, error)
}

// Heard reports whether everything said on a channel in range of site has been heard by every
// cockpit that can still hear it (#1138): the frequency is only clear once the
// last voice on it has finished playing everywhere, not once the console has
// sent it. A listener that is gone or retuned is let off what it owed. A record
// that cannot be read is clear, with the error: it costs the courtesy, never
// the transmission.
func Heard(ctx context.Context, hearings Hearings, channel contract.FrequencyHz, site Site,
	listening func(ctx context.Context, listener string) bool) (bool, error) {
	if hearings == nil || channel == 0 {
		return true, nil
	}
	owed, err := hearings.OwedOn(ctx, channel, site)
	if err != nil {
		return true, err
	}
	quiet := true
	for id, listeners := range owed {
		for _, listener := range listeners {
			if listening != nil && !listening(ctx, listener) {
				_ = hearings.Heard(ctx, id, listener)
				continue
			}
			quiet = false
		}
	}
	return quiet, nil
}

// LongestHearing is the most an AI aircraft waits for the real pilots on its
// channel: a cockpit's queue two minutes behind is a cockpit to stop waiting
// for, as no single transmission is longer (redis.longestClaim).
const LongestHearing = 2 * time.Minute

// hearingPoll is how often a waiter looks again.
const hearingPoll = 250 * time.Millisecond

// AwaitHearing waits until nobody owes id: every listener has heard it, or
// cannot (listening says whether a listener still can), or the deadline has
// passed. A record that cannot be read costs the wait, never the call: the
// error is returned with the wait abandoned, and the caller goes on.
func AwaitHearing(ctx context.Context, hearings Hearings, id string, deadline time.Time,
	listening func(ctx context.Context, listener string) bool, now func() time.Time) error {
	if hearings == nil {
		return nil
	}
	if now == nil {
		now = time.Now
	}
	for {
		owed, err := hearings.Owed(ctx, id)
		if err != nil {
			return err
		}
		waiting := false
		for _, listener := range owed {
			if listening != nil && !listening(ctx, listener) {
				// Gone or retuned: what it would have heard it no longer will.
				_ = hearings.Heard(ctx, id, listener)
				continue
			}
			waiting = true
		}
		if !waiting || !now().Before(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(hearingPoll):
		}
	}
}
