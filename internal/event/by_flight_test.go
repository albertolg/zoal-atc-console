package event_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

func about(flight, id string) event.Delivery {
	return event.Delivery{EntryID: id, Event: event.Envelope{ID: id, FlightID: flight}}
}

func named(envelope *event.Envelope) string { return envelope.FlightID }

func reports(deliveries ...event.Delivery) *scripted {
	return &scripted{fresh: map[string][]event.Delivery{"telemetry": deliveries}}
}

// following runs a consumer until the test stops it, and is what it returned.
func following(t *testing.T, stream *scripted, lanes int, handle event.Handler) (stop func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- (&event.Subscription{Stream: "telemetry"}).FollowByFlight(ctx, stream, lanes, named, handle)
	}()
	return func() error { cancel(); return <-done }
}

const within = 3 * time.Second

func TestAFlightsEntriesAreHandledInOrderAndNeverTwoAtOnce(t *testing.T) {
	const flights, entries = 5, 40
	var all []event.Delivery
	for i := range entries {
		for f := range flights {
			all = append(all, about(fmt.Sprint(f), fmt.Sprintf("%d-%d", f, i)))
		}
	}
	var mu sync.Mutex
	handled, working := map[string][]string{}, map[string]bool{}
	count := 0
	stop := following(t, reports(all...), 3, func(_ context.Context, deliveries []event.Delivery) error {
		flight := deliveries[0].Event.FlightID
		mu.Lock()
		assert.False(t, working[flight], "flight %s was already being handled", flight)
		working[flight] = true
		assert.LessOrEqual(t, len(working), 3, "more flights at once than lanes")
		mu.Unlock()
		time.Sleep(time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		for _, delivery := range deliveries {
			assert.Equal(t, flight, delivery.Event.FlightID)
			handled[flight] = append(handled[flight], delivery.EntryID)
			count++
		}
		delete(working, flight)
		return nil
	})
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return count == flights*entries }, within, time.Millisecond)
	require.NoError(t, stop())

	for f := range flights {
		var want []string
		for i := range entries {
			want = append(want, fmt.Sprintf("%d-%d", f, i))
		}
		assert.Equal(t, want, handled[fmt.Sprint(f)])
	}
}

func TestWhatArrivesForABusyFlightWaitsForItsNextCall(t *testing.T) {
	stream := reports(about("a", "1"))
	started, release := make(chan []string), make(chan struct{})
	stop := following(t, stream, 2, func(_ context.Context, deliveries []event.Delivery) error {
		var ids []string
		for _, delivery := range deliveries {
			ids = append(ids, delivery.EntryID)
		}
		started <- ids
		<-release
		return nil
	})
	assert.Equal(t, []string{"1"}, <-started)

	// The first is claimed again meanwhile, having been held so long.
	stream.mu.Lock()
	stream.stale = map[string][]event.Delivery{"telemetry": {about("a", "1")}}
	stream.fresh["telemetry"] = []event.Delivery{about("a", "2"), about("b", "3"), about("a", "4")}
	stream.mu.Unlock()
	assert.Equal(t, []string{"3"}, <-started, "another flight is not held up")
	release <- struct{}{}
	release <- struct{}{}
	assert.Equal(t, []string{"2", "4"}, <-started)
	release <- struct{}{}
	require.NoError(t, stop())
}

func TestStoppingWaitsForWhatIsBeingHandled(t *testing.T) {
	started := make(chan struct{})
	finished := false
	stop := following(t, reports(about("a", "1")), 1, func(ctx context.Context, _ []event.Delivery) error {
		close(started)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		finished = true
		return ctx.Err()
	})
	<-started
	require.NoError(t, stop(), "a context that ended is not a failure")
	assert.True(t, finished)
}

func TestAFailureHandlingOneFlightStopsTheConsumer(t *testing.T) {
	refused := errors.New("store unreachable")
	err := (&event.Subscription{Stream: "telemetry"}).FollowByFlight(t.Context(), reports(about("a", "1")), 2, named,
		func(context.Context, []event.Delivery) error { return refused })
	assert.ErrorIs(t, err, refused)
}

// What one console holds is bounded, however slow the flights are.
func TestReadingWaitsWhileTooManyAreUnfinished(t *testing.T) {
	var all []event.Delivery
	for i := range 200 {
		all = append(all, about("", fmt.Sprint(i)))
	}
	stream := reports(all...)
	release := make(chan struct{})
	var mu sync.Mutex
	handled := 0
	stop := following(t, stream, 1, func(context.Context, []event.Delivery) error {
		<-release
		mu.Lock()
		defer mu.Unlock()
		handled++
		return nil
	})
	reads := func() int { stream.mu.Lock(); defer stream.mu.Unlock(); return len(stream.calls) }
	require.Eventually(t, func() bool { return reads() == 2 }, within, time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	assert.Equal(t, 2, reads(), "nothing more is read while the first batch does not fit")

	close(release)
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return handled == 200 }, within, time.Millisecond)
	require.NoError(t, stop())
}
