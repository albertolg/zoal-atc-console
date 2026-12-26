package transmission

import (
	"context"
	"sync"
	"time"
)

const (
	// DefaultSweep is how often a worker looks for stations it did not queue for.
	DefaultSweep = 5 * time.Second
	// lookAgain is how long a station with something still waiting is left before
	// it is tried again: for its channel to go quiet, for a paused pilot, or for
	// the console holding its microphone.
	lookAgain = 200 * time.Millisecond
	// stationsAtOnce is how many stations one console speaks for at once. A
	// station takes some twenty calls to Redis for each transmission.
	stationsAtOnce = 32
)

// stations is every station where something may be waiting to be said, and which
// of them are being worked. The zero value is ready to use.
type stations struct {
	mu sync.Mutex
	// now are to be tried at once, later once lookAgain has passed. One being
	// worked can be in either, and is tried again when it is finished.
	now, later, working map[string]bool
	wake                chan struct{}
}

func (s *stations) init() {
	if s.wake == nil {
		s.now, s.later, s.working = map[string]bool{}, map[string]bool{}, map[string]bool{}
		s.wake = make(chan struct{}, 1)
	}
}

// waking is signalled when a station is to be tried at once.
func (s *stations) waking() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	return s.wake
}

func (s *stations) add(names ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	for _, name := range names {
		s.now[name] = true
	}
	s.signal()
}

func (s *stations) signal() {
	if len(s.now) == 0 {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// take hands over the stations to try, each to be finished before it is handed
// over again. again adds those that were left for later.
func (s *stations) take(again bool) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if again {
		for name := range s.later {
			s.now[name] = true
		}
		clear(s.later)
	}
	var names []string
	for name := range s.now {
		if !s.working[name] {
			names = append(names, name)
			s.working[name] = true
			delete(s.now, name)
		}
	}
	return names
}

// finished gives a station back, to be tried again later if something may still
// be waiting there.
func (s *stations) finished(name string, more bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.working, name)
	if more {
		s.later[name] = true
	}
	if s.now[name] {
		s.signal()
	}
}

// speak says what is waiting on every station, different stations side by side
// and each by one goroutine, until the context ends. It returns once every
// station is finished with.
//
// Only a station with something in line is looked at. Every role's loop used to
// look at every station this console had ever queued for between two reads of
// its stream: with 165 of them the reading fell ten minutes behind, and
// transmissions were trimmed off the stream unread (25 December 2026).
func (w *Worker) speak(ctx context.Context) error {
	working, stop := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	failed := make(chan error, 1)
	lanes := make(chan struct{}, stationsAtOnce)
	beat := time.NewTicker(min(lookAgain, w.config.ReadBlock, w.config.Sweep))
	defer beat.Stop()
	var swept time.Time
	for {
		again := false
		select {
		case <-ctx.Done():
			return nil
		case err := <-failed:
			return err
		case <-w.stations.waking():
		case <-beat.C:
			again = true
			if now := time.Now(); now.Sub(swept) >= w.config.Sweep {
				w.sweep(ctx)
				swept = now
			}
		}
		for _, station := range w.stations.take(again) {
			running.Go(func() {
				more, err := true, error(nil)
				defer func() { w.stations.finished(station, more) }()
				select {
				case lanes <- struct{}{}:
				case <-working.Done():
					return
				}
				defer func() { <-lanes }()
				if more, err = w.drain(working, station); err != nil && working.Err() == nil {
					select {
					case failed <- err:
					default:
					}
				}
			})
		}
	}
}

// sweep adds every station the arbiter says has something waiting.
//
// A worker knows only of the stations this process queued for. A transmission is
// acknowledged once it is in line, so one put there by a console that stopped
// before saying it would otherwise wait in Redis until something else was queued
// on that station.
func (w *Worker) sweep(ctx context.Context) {
	lined, ok := w.airtime.(Lined)
	if !ok {
		return
	}
	names, err := lined.Lined(ctx)
	if err != nil {
		w.log.Debug("stations with transmissions waiting not read", "error", err)
		return
	}
	w.stations.add(names...)
}
