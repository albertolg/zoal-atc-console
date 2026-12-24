package event_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// scripted is a stream that hands out what a test queued and records how it
// was asked.
type scripted struct {
	mu      sync.Mutex
	groups  []string
	calls   []string
	stale   map[string][]event.Delivery
	fresh   map[string][]event.Delivery
	failing error
}

func (s *scripted) EnsureGroup(_ context.Context, stream, group string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups = append(s.groups, stream+"/"+group)
	return nil
}

func (s *scripted) Publish(context.Context, string, event.Envelope) (string, error) { return "", nil }

func (s *scripted) ReadNew(_ context.Context, stream, _, consumer string, _ int64, _ time.Duration) ([]event.Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "read "+stream+" as "+consumer)
	if s.failing != nil {
		return nil, s.failing
	}
	out := s.fresh[stream]
	delete(s.fresh, stream)
	return out, nil
}

func (s *scripted) ClaimStale(_ context.Context, stream, _, consumer string, _ time.Duration, _ int64) ([]event.Delivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "claim "+stream+" as "+consumer)
	out := s.stale[stream]
	delete(s.stale, stream)
	return out, nil
}

func (s *scripted) Ack(context.Context, string, string, ...string) error { return nil }

func entry(id string) event.Delivery { return event.Delivery{EntryID: id} }

func TestUnsetPaceTakesTheWorkersBatchAndTheSharedWaits(t *testing.T) {
	pace := (&event.Pace{}).Or(32)
	assert.Equal(t, event.Pace{BatchSize: 32, ReadBlock: time.Second, ClaimIdle: 30 * time.Second}, pace)

	chosen := event.Pace{BatchSize: 4, ReadBlock: 50 * time.Millisecond, ClaimIdle: time.Minute}
	assert.Equal(t, chosen, chosen.Or(32), "what was set is kept")
}

func TestAPassTakesStaleWorkBeforeNew(t *testing.T) {
	stream := &scripted{
		stale: map[string][]event.Delivery{"weather": {entry("old")}},
		fresh: map[string][]event.Delivery{"weather": {entry("new-1"), entry("new-2")}},
	}
	var handled []string
	subscription := event.Subscription{Stream: "weather", Group: "projection", Consumer: "a"}

	err := subscription.Pass(context.Background(), stream, event.Each(func(_ context.Context, delivery event.Delivery) error {
		handled = append(handled, delivery.EntryID)
		return nil
	}))

	require.NoError(t, err)
	assert.Equal(t, []string{"old", "new-1", "new-2"}, handled)
	assert.Equal(t, []string{"claim weather as a", "read weather as a"}, stream.calls)
}

func TestAnEntryThatFailsStopsTheBatch(t *testing.T) {
	stream := &scripted{stale: map[string][]event.Delivery{"weather": {entry("1"), entry("2"), entry("3")}}}
	refused := errors.New("store unreachable")
	var handled []string

	err := (&event.Subscription{Stream: "weather"}).Pass(context.Background(), stream,
		event.Each(func(_ context.Context, delivery event.Delivery) error {
			handled = append(handled, delivery.EntryID)
			if delivery.EntryID == "2" {
				return refused
			}
			return nil
		}))

	assert.ErrorIs(t, err, refused)
	assert.Equal(t, []string{"1", "2"}, handled, "the rest is left to be claimed again")
	assert.Equal(t, []string{"claim weather as "}, stream.calls, "nothing new is read behind a failure")
}

func TestFollowingRunsItsOtherWorkOnEveryPassAndEndsWithTheContext(t *testing.T) {
	stream := &scripted{}
	ctx, cancel := context.WithCancel(context.Background())
	passes := 0

	err := (&event.Subscription{Stream: "stt", Group: "routing", Consumer: "a"}).Follow(ctx, stream,
		func(context.Context, []event.Delivery) error { return nil },
		func(context.Context) error {
			passes++
			if passes == 3 {
				cancel()
			}
			return nil
		})

	require.NoError(t, err, "a context that ended is not a failure")
	assert.Equal(t, 3, passes)
	assert.Equal(t, []string{"stt/routing"}, stream.groups)
}

func TestFollowingReturnsAFailureAndSkipsWhatComesAfterIt(t *testing.T) {
	broken := errors.New("redis is gone")
	stream := &scripted{failing: broken}
	ran := false

	err := (&event.Subscription{Stream: "stt"}).Follow(context.Background(), stream,
		func(context.Context, []event.Delivery) error { return nil },
		func(context.Context) error { ran = true; return nil })

	assert.ErrorIs(t, err, broken)
	assert.False(t, ran)
}

func TestSeveralStreamsAreReadInTurnByOneConsumer(t *testing.T) {
	stream := &scripted{fresh: map[string][]event.Delivery{"a": {entry("a1")}, "b": {entry("b1")}}}
	ctx, cancel := context.WithCancel(context.Background())
	var handled []string
	subscriptions := []event.Subscription{
		{Stream: "a", Group: "record", Consumer: "c"},
		{Stream: "b", Group: "record", Consumer: "c"},
	}

	err := event.FollowEach(ctx, stream, subscriptions, func(from event.Subscription) event.Handler {
		return event.Each(func(_ context.Context, delivery event.Delivery) error {
			handled = append(handled, from.Stream+":"+delivery.EntryID)
			if len(handled) == 2 {
				cancel()
			}
			return nil
		})
	})

	require.NoError(t, err)
	assert.Equal(t, []string{"a:a1", "b:b1"}, handled)
	assert.Equal(t, []string{"a/record", "b/record"}, stream.groups)
}

func TestLoopsRunTogetherAndTheFirstFailureIsReturned(t *testing.T) {
	failed := errors.New("a follower stopped")

	err := event.Together(t.Context(),
		func(ctx context.Context) error { <-ctx.Done(); return nil },
		func(context.Context) error { return failed },
	)
	assert.ErrorIs(t, err, failed)

	done, stop := context.WithCancel(context.Background())
	stop()
	assert.NoError(t, event.Together(done, func(context.Context) error { return failed }),
		"a failure after the caller stopped is the stopping")
}
