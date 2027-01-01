package main

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

type supervisor struct {
	log *slog.Logger

	mu      sync.Mutex
	failing map[string]failure
	// running is every component started and not yet stopped, by name, and idle is
	// told each time one stops.
	running map[string]int
	idle    chan struct{}
}

type failure struct {
	Reason string `json:"reason"`
	Runs   int    `json:"consecutive_failures"`
}

const (
	// firstBackoff and maxBackoff bound how hard a failing component retries.
	// A restart that is instant hammers whatever it could not reach; one that
	// waits minutes means a facility is down long after Redis came back.
	firstBackoff = time.Second
	maxBackoff   = 30 * time.Second
	// settled is how long a component has to run before its next failure is
	// treated as a fresh problem rather than as part of the same one. A worker
	// that has been up for a minute and then trips has not been crash-looping.
	settled = time.Minute
	// stopsWithin is how long a console waits for its components once it is told to stop.
	// It closes its sockets and its web server meanwhile. Docker kills it 10 s after
	// asking.
	stopsWithin = 8 * time.Second
)

func newSupervisor(log *slog.Logger) *supervisor {
	return &supervisor{log: log, failing: map[string]failure{},
		running: map[string]int{}, idle: make(chan struct{}, 1)}
}

// start runs a component beside the others, until the context ends and it has put away
// what it holds.
func (s *supervisor) start(ctx context.Context, name string, work func(context.Context) error) {
	s.mu.Lock()
	s.running[name]++
	s.mu.Unlock()
	go func() {
		defer s.ended(name)
		s.run(ctx, name, work)
	}()
}

func (s *supervisor) ended(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[name]--; s.running[name] == 0 {
		delete(s.running, name)
	}
	select {
	case s.idle <- struct{}{}:
	default:
	}
}

// wait returns when every component has stopped, or the context ends, and names those
// that had not.
//
// A component may have something to do once it is told to stop, and Redis is closed
// after this: the fleet hands its aircraft to another console. Nothing waited for it,
// and of 184 consoles that stopped with a fleet before 1 January 2027, 51 had exited
// first. Each left its aircraft unflown until their leases lapsed, 15 s later.
func (s *supervisor) wait(ctx context.Context) []string {
	for {
		s.mu.Lock()
		left := slices.Sorted(maps.Keys(s.running))
		s.mu.Unlock()
		if len(left) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return left
		case <-s.idle:
		}
	}
}

// run keeps one component running until the context ends.
func (s *supervisor) run(ctx context.Context, name string, work func(context.Context) error) {
	backoff, consecutive := firstBackoff, 0
	for ctx.Err() == nil {
		// Cleared on every attempt, so what an operator reads is the state of
		// the console now rather than everything that has ever gone wrong with
		// it. The log keeps the history.
		s.attempting(name)
		started := time.Now()
		err := work(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			// A worker that returns without an error has finished what it was
			// for. Nothing here is that, but a component that ever becomes so
			// should not be restarted in a loop.
			s.log.Info("component finished", "component", name)
			return
		}
		if time.Since(started) > settled {
			// It ran for a while before tripping, so this is a fresh problem
			// rather than the same one going round again.
			backoff, consecutive = firstBackoff, 0
		}
		consecutive++
		s.failed(name, err, consecutive)
		s.log.Error("component failed, restarting", "component", name,
			"error", err, "retry_in", backoff, "consecutive_failures", consecutive)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (s *supervisor) failed(name string, err error, consecutive int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing[name] = failure{Reason: err.Error(), Runs: consecutive}
}

// attempting marks a component as running again. It is deliberately optimistic:
// a component that fails immediately is recorded as failing again a moment
// later, and one that recovers stops being reported without anything having to
// decide when it is well.
func (s *supervisor) attempting(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failing, name)
}

// reported is failures as the operator's model reads them.
func (s *supervisor) reported() map[string]webmodel.Failing {
	failures := s.failures()
	if failures == nil {
		return nil
	}
	out := make(map[string]webmodel.Failing, len(failures))
	for name, f := range failures {
		out[name] = webmodel.Failing{Reason: f.Reason, Runs: f.Runs}
	}
	return out
}

// failures is what an operator, or a load balancer, is told about a console
// that is running but not whole.
func (s *supervisor) failures() map[string]failure {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failing) == 0 {
		return nil
	}
	out := make(map[string]failure, len(s.failing))
	maps.Copy(out, s.failing)
	return out
}
