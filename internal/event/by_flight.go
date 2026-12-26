package event

import (
	"context"
	"sync"
)

// waitingPerLane is how many entries one console may hold read and unfinished
// for each flight it handles at once. Entries are small and a flight's are
// handled together, so this is reached only when every lane is slow.
const waitingPerLane = 64

// FollowByFlight reads the stream as Follow does, and handles different flights
// side by side, at most lanes of them at once.
//
// handle is given everything waiting for one flight, in order, and is never
// called twice at once for the same flight. What arrives for a flight meanwhile
// waits for its next call, so a slow flight holds up nobody else and one that
// has fallen behind catches up in one call.
//
// flightOf is which flight an entry is about, for the worker that knows its
// payload: not every publisher names the flight on the envelope. An entry about
// none is handled alone.
//
// An error from handle stops the consumer, as a Handler's does. It returns once
// every call has, so nothing is still being handled afterwards.
func (s *Subscription) FollowByFlight(ctx context.Context, port Stream, lanes int, flightOf func(*Envelope) string, handle Handler) error {
	working, stop := context.WithCancel(ctx)
	by := &byFlight{
		ctx: working, handle: handle, flightOf: flightOf, most: max(lanes, 1) * waitingPerLane,
		lanes: make(chan struct{}, max(lanes, 1)), freed: make(chan struct{}, 1),
		held: map[string]bool{}, waiting: map[string][]Delivery{},
	}
	defer by.running.Wait()
	defer stop()
	return s.Follow(ctx, port, by.take, by.failed)
}

// byFlight is what one consumer has read and not finished, by flight.
type byFlight struct {
	ctx      context.Context
	handle   Handler
	flightOf func(*Envelope) string
	most     int
	lanes    chan struct{}
	freed    chan struct{}
	running  sync.WaitGroup

	mu   sync.Mutex
	held map[string]bool
	// waiting has a key for every flight being handled, with what has arrived
	// for it since.
	waiting map[string][]Delivery
	err     error
}

// take gives each entry to its flight, waiting while too many are unfinished.
func (b *byFlight) take(ctx context.Context, deliveries []Delivery) error {
	for _, delivery := range deliveries {
		for b.full() {
			select {
			case <-b.freed:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := b.failed(ctx); err != nil {
			return err
		}
		b.give(delivery)
	}
	return nil
}

func (b *byFlight) full() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.held) >= b.most
}

func (b *byFlight) failed(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

func (b *byFlight) give(delivery Delivery) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.held[delivery.EntryID] {
		// Unfinished for so long that this consumer's own stale read found it.
		return
	}
	b.held[delivery.EntryID] = true
	flight := "entry:" + delivery.EntryID
	if named := b.flightOf(&delivery.Event); named != "" {
		flight = "flight:" + named
	}
	already, busy := b.waiting[flight]
	b.waiting[flight] = append(already, delivery)
	if !busy {
		b.running.Go(func() { b.work(flight) })
	}
}

// work handles one flight until nothing is waiting for it. Between calls it
// gives up its lane, so that flights take turns.
func (b *byFlight) work(flight string) {
	for {
		select {
		case b.lanes <- struct{}{}:
		case <-b.ctx.Done():
			return
		}
		b.mu.Lock()
		deliveries := b.waiting[flight]
		b.waiting[flight] = nil
		b.mu.Unlock()

		err := b.handle(b.ctx, deliveries)
		<-b.lanes

		b.mu.Lock()
		for _, delivery := range deliveries {
			delete(b.held, delivery.EntryID)
		}
		if err != nil && b.err == nil {
			b.err = err
		}
		done := len(b.waiting[flight]) == 0 || b.err != nil
		if done {
			delete(b.waiting, flight)
		}
		b.mu.Unlock()
		select {
		case b.freed <- struct{}{}:
		default:
		}
		if done {
			return
		}
	}
}
