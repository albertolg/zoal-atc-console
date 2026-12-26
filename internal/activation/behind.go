package activation

import (
	"log/slog"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

const (
	// forgetEvery is how often the flights that have gone are looked for.
	forgetEvery = 10 * time.Second
	// rememberedFor is how long after its last report a flight is remembered.
	rememberedFor = 10 * time.Minute
	// mostUnshown is how many windows of one flight are kept to be counted.
	mostUnshown = 100
)

// behind is which windows of each flight's movement this console has shown its
// controllers, and how far short of all of them it is falling.
type behind struct {
	mu      sync.Mutex
	flights map[string]*shown
	forgot  time.Time
	// passed is the windows a later one was shown in place of, and unfinished
	// the reports that could not be carried, err being why the last could not.
	passed     event.Late
	unfinished event.Late
	err        error
}

// shown is one flight's newest window shown, the newest it has reported in, when
// that was, and the windows it has reported in that are still to be shown.
type shown struct {
	window, last int64
	seen         time.Time
	unshown      []unshown
}

type unshown struct {
	window int64
	at     time.Time
}

func newBehind() *behind { return &behind{flights: map[string]*shown{}} }

// reported notes a window the flight has reported in. One earlier than the
// newest shown has been passed over already.
func (b *behind) reported(flightID string, window int64, at, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	flight, found := b.flights[flightID]
	if !found {
		flight = &shown{window: -1, last: -1}
		b.flights[flightID] = flight
	}
	if at.After(flight.seen) {
		flight.seen = at
	}
	if window <= flight.last {
		return
	}
	flight.last = window
	switch {
	case window < flight.window:
		b.passed.Note(1, now.Sub(at))
	case window > flight.window && len(flight.unshown) < mostUnshown:
		flight.unshown = append(flight.unshown, unshown{window: window, at: at})
	}
}

// told reports whether this flight has already had a world change published for
// this window, or a later one, by this console.
func (b *behind) told(flightID string, window int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	flight, found := b.flights[flightID]
	return found && flight.window >= window
}

// tell records that it has, and passes over the earlier ones it stands for.
func (b *behind) tell(flightID string, window int64, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	flight, found := b.flights[flightID]
	if !found {
		return
	}
	flight.window = max(flight.window, window)
	for len(flight.unshown) > 0 && flight.unshown[0].window <= window {
		if first := flight.unshown[0]; first.window < window {
			b.passed.Note(1, now.Sub(first.at))
		}
		flight.unshown = flight.unshown[1:]
	}
}

// unworked drops what was reported while there was nobody to show it to.
func (b *behind) unworked(flightID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if flight, found := b.flights[flightID]; found {
		flight.unshown = nil
	}
}

// failed notes reports left to be claimed again.
func (b *behind) failed(reports int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.unfinished.Note(reports, 0)
	b.err = err
}

// log says how far behind this console is, once in a while, and forgets the
// flights that have stopped reporting.
func (b *behind) log(now time.Time, log *slog.Logger) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.passed.Say(now, log, "position reports passed over for newer ones: this console is behind")
	b.unfinished.Say(now, log, "position reports not carried, and left to be claimed again", "error", b.err)
	if elapsed := now.Sub(b.forgot); elapsed >= 0 && elapsed < forgetEvery {
		return
	}
	b.forgot = now
	for id, flight := range b.flights {
		if now.Sub(flight.seen) > rememberedFor {
			delete(b.flights, id)
		}
	}
}
