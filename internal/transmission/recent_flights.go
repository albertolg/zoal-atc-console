package transmission

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// recentFor is how long the stations waiting for their channels share one list
// of flights: the time between two looks at a station.
const recentFor = lookAgain

// recentFlights is one list of flights shared by the stations that ask for it
// within recentFor. Those that ask while it is being read wait for that read.
// A read that failed is not kept. The zero value is ready to use.
type recentFlights struct {
	mu   sync.Mutex
	last *flightsRead
}

// flightsRead is one read of the list. Its result is written before done is
// closed and not changed after.
type flightsRead struct {
	began   time.Time
	done    chan struct{}
	records []flight.Record
	err     error
}

// list is the shared list, and whether its read began after this caller asked.
// Its age is counted from when the read began. A caller that waited for a read
// takes it however long it took.
func (r *recentFlights) list(ctx context.Context, flights Listeners, now func() time.Time) (records []flight.Record, fresh bool, err error) {
	for {
		r.mu.Lock()
		read := r.last
		if read == nil || !read.usable(now()) {
			read = &flightsRead{began: now(), done: make(chan struct{})}
			r.last = read
			r.mu.Unlock()
			read.records, read.err = flights.List(ctx)
			close(read.done)
			return read.records, true, read.err
		}
		r.mu.Unlock()
		select {
		case <-read.done:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
		if errors.Is(read.err, context.Canceled) && ctx.Err() == nil {
			continue // whoever was reading stopped; this caller has not
		}
		return read.records, false, read.err
	}
}

// usable is whether a caller at now may take this read, or wait for it.
func (r *flightsRead) usable(now time.Time) bool {
	select {
	case <-r.done:
	default:
		return true
	}
	age := now.Sub(r.began)
	return r.err == nil && age >= 0 && age < recentFor
}

// stillAudible is audible for a station that may be waiting for its channel,
// which asks every lookAgain. That somebody hears the channel may come from a
// list recentFor old: at worst the station waits one look longer after the last
// pilot left. That nobody does is always read afresh, because the transmission
// then goes at once: a pilot who has just tuned in must not have it start over
// what is already being said.
func (w *Worker) stillAudible(ctx context.Context, addressee string, channel contract.FrequencyHz, now time.Time) bool {
	listeners, ok := w.flights.(Listeners)
	if !ok {
		return true
	}
	records, fresh, err := w.recent.list(ctx, &pilotsOnly{listeners}, w.config.Now)
	if _, narrow := listeners.(PilotListeners); narrow && err == nil && flight.Simulated(addressee) {
		// The shared list is the pilots; how far each is from this aircraft
		// needs its own record too.
		if speaker, found, _ := w.flights.Get(ctx, addressee); found {
			records = append(slices.Clip(records), speaker)
		}
	}
	if err != nil || flight.Audible(records, addressee, channel, w.config.Freshness, now) {
		return true
	}
	return !fresh && w.audible(ctx, addressee, channel, now)
}
