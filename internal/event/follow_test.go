package event_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// refusing is a scripted stream whose store also fails to make a group or to
// hand over stale work.
type refusing struct {
	scripted
	group, claim error
}

func (r *refusing) EnsureGroup(ctx context.Context, stream, group string) error {
	if r.group != nil {
		return r.group
	}
	return r.scripted.EnsureGroup(ctx, stream, group)
}

func (r *refusing) ClaimStale(ctx context.Context, stream, group, consumer string, idle time.Duration, count int64) ([]event.Delivery, error) {
	if r.claim != nil {
		return nil, r.claim
	}
	return r.scripted.ClaimStale(ctx, stream, group, consumer, idle, count)
}

// unasked is the handler of a stream nothing should be delivered from.
func unasked(t *testing.T) event.Handler {
	return func(context.Context, []event.Delivery) error {
		t.Error("handled a delivery that was never read")
		return nil
	}
}

// followers are the two loops a worker reads with, which make the same
// promises about failing and stopping.
func followers() map[string]func(context.Context, event.Stream, event.Handler) error {
	subscription := event.Subscription{Stream: "stt", Group: "routing", Consumer: "a"}
	return map[string]func(context.Context, event.Stream, event.Handler) error{
		"one stream": func(ctx context.Context, port event.Stream, handle event.Handler) error {
			return subscription.Follow(ctx, port, handle)
		},
		"several streams": func(ctx context.Context, port event.Stream, handle event.Handler) error {
			return event.FollowEach(ctx, port, []event.Subscription{subscription},
				func(event.Subscription) event.Handler { return handle })
		},
	}
}

// Without its group a consumer has no place in the stream, and reading anyway
// would take work it could never acknowledge.
func TestNothingIsReadWithoutAConsumerGroup(t *testing.T) {
	gone := errors.New("redis is gone")
	for name, follow := range followers() {
		t.Run(name, func(t *testing.T) {
			stream := &refusing{group: gone}
			require.ErrorIs(t, follow(t.Context(), stream, unasked(t)), gone)
			assert.Empty(t, stream.calls)
		})
	}
}

// Stale work has waited longest. A store that cannot say what is stale does not
// get to have new work taken ahead of it.
func TestNewWorkIsNotReadWhenStaleWorkCannotBeClaimed(t *testing.T) {
	gone := errors.New("redis is gone")
	for name, follow := range followers() {
		t.Run(name, func(t *testing.T) {
			stream := &refusing{claim: gone}
			require.ErrorIs(t, follow(t.Context(), stream, unasked(t)), gone)
			assert.Empty(t, stream.calls)
		})
	}
}

// Stopping a console cuts off whatever its workers were doing. The error that
// comes of it is the stopping, and must not be reported as a worker failing.
func TestAnEntryCutOffByTheConsoleStoppingIsNotAFailure(t *testing.T) {
	for name, follow := range followers() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stream := &scripted{stale: map[string][]event.Delivery{"stt": {entry("1")}}}

			err := follow(ctx, stream, func(ctx context.Context, _ []event.Delivery) error {
				cancel()
				return ctx.Err()
			})

			require.NoError(t, err)
			assert.Equal(t, []string{"claim stt as a"}, stream.calls, "nothing more is taken on the way out")
		})
	}
}

// Work done on the same beat as the reading is part of the pass: when it fails
// the consumer stops there, before the steps behind it.
func TestAFailureAfterAPassStopsTheStepsBehindIt(t *testing.T) {
	broken := errors.New("the projection was not saved")
	ran := false

	err := (&event.Subscription{Stream: "stt"}).Follow(t.Context(), &scripted{},
		func(context.Context, []event.Delivery) error { return nil },
		func(context.Context) error { return broken },
		func(context.Context) error { ran = true; return nil })

	require.ErrorIs(t, err, broken)
	assert.False(t, ran)
}

// A console told to stop while it is still joining its streams has stopped, not
// failed.
func TestStoppingWhileJoiningAStreamIsNotAFailure(t *testing.T) {
	for name, follow := range followers() {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			assert.NoError(t, follow(ctx, &refusing{group: ctx.Err()}, unasked(t)))
		})
	}
}
