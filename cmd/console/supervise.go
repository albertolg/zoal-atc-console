package main

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"time"

	webmodel "github.com/x-z7a/zoal-atc-console/internal/web/model"
)

type supervisor struct {
	log *slog.Logger

	mu      sync.Mutex
	failing map[string]failure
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
)

func newSupervisor(log *slog.Logger) *supervisor {
	return &supervisor{log: log, failing: map[string]failure{}}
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
