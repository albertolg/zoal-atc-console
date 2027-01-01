package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// The failure this exists for: a worker that cannot reach shared state must not
// take the console, and the sockets it is holding, down with it.
func TestAFailingComponentIsRestartedRatherThanFatal(t *testing.T) {
	supervisor := newSupervisor(quiet())
	ctx := t.Context()

	var runs atomic.Int64
	done := make(chan struct{})
	go func() {
		supervisor.run(ctx, "flaky", func(context.Context) error {
			if runs.Add(1) >= 3 {
				close(done)
				<-ctx.Done()
				return ctx.Err()
			}
			return fmt.Errorf("redis is unreachable")
		})
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a failing component was not restarted")
	}
	assert.GreaterOrEqual(t, runs.Load(), int64(3))
}

// What an operator reads is the state of the console now: the component that is
// failing, and how many times in a row it has.
func TestAFailingComponentIsReportedWhileItIsFailing(t *testing.T) {
	supervisor := newSupervisor(quiet())
	ctx := t.Context()

	failing := make(chan struct{}, 1)
	go func() {
		supervisor.run(ctx, "surveillance", func(context.Context) error {
			select {
			case failing <- struct{}{}:
			default:
			}
			return fmt.Errorf("consumer group is gone")
		})
	}()

	<-failing
	require.Eventually(t, func() bool {
		reported := supervisor.failures()
		if len(reported) == 0 {
			return false
		}
		return reported["surveillance"].Reason == "consumer group is gone" &&
			reported["surveillance"].Runs >= 1
	}, 5*time.Second, 10*time.Millisecond)
}

// A console that is shutting down is not a console whose components are broken.
func TestShutdownStopsTheSupervisorWithoutRestarting(t *testing.T) {
	supervisor := newSupervisor(quiet())
	ctx, cancel := context.WithCancel(context.Background())

	var runs atomic.Int64
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		supervisor.run(ctx, "routing", func(ctx context.Context) error {
			runs.Add(1)
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	require.Eventually(t, func() bool { return runs.Load() == 1 }, 2*time.Second, 5*time.Millisecond)
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the supervisor kept going after the console stopped")
	}
	assert.Equal(t, int64(1), runs.Load(), "a cancelled context is not a failure to retry")
	assert.Empty(t, supervisor.failures())
}

// The fleet hands its aircraft to another console once it is told to stop, and a console
// that exits first leaves them unflown until their leases lapse.
func TestAStoppingConsoleWaitsForWhatItsComponentsPutAway(t *testing.T) {
	supervisor := newSupervisor(quiet())
	ctx, stop := context.WithCancel(t.Context())
	var handedOver atomic.Bool
	flying := make(chan struct{})
	supervisor.start(ctx, "ai simulator", func(ctx context.Context) error {
		close(flying)
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		handedOver.Store(true)
		return nil
	})
	supervisor.start(ctx, "routing", func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	<-flying
	stop()
	assert.Empty(t, supervisor.wait(t.Context()))
	assert.True(t, handedOver.Load())
}

// One that does not stop is named, and holds the console up no longer than it is given.
func TestAComponentThatDoesNotStopIsNotWaitedForForever(t *testing.T) {
	supervisor := newSupervisor(quiet())
	stuck := make(chan struct{})
	defer close(stuck)
	supervisor.start(t.Context(), "stuck", func(context.Context) error {
		<-stuck
		return nil
	})
	waiting, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	assert.Equal(t, []string{"stuck"}, supervisor.wait(waiting))
}

// A component that finishes what it was for is finished, not restarted.
func TestAComponentThatReturnsCleanlyIsNotRestarted(t *testing.T) {
	supervisor := newSupervisor(quiet())
	var runs atomic.Int64
	supervisor.run(context.Background(), "one-shot", func(context.Context) error {
		runs.Add(1)
		return nil
	})
	assert.Equal(t, int64(1), runs.Load())
	assert.Empty(t, supervisor.failures())
}
