package event_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// departed is a store with consumers left behind in it: how many each prune
// finds, and when and how it was asked.
type departed struct {
	found []int
	err   error
	// before runs ahead of each answer, for a test that stops the console
	// while the store is being asked.
	before func()
	asked  []time.Time
	idle   []time.Duration
}

func (d *departed) PruneConsumers(_ context.Context, idle time.Duration) (int, error) {
	if d.before != nil {
		d.before()
	}
	d.asked = append(d.asked, time.Now())
	d.idle = append(d.idle, idle)
	if d.err != nil {
		return 0, d.err
	}
	if len(d.found) == 0 {
		return 0, nil
	}
	count := d.found[0]
	d.found = d.found[1:]
	return count, nil
}

// A console with nothing configured prunes as it starts and every ten minutes
// after, and leaves alone any consumer that has read within the hour.
func TestDeadConsumersArePrunedAtOnceAndThenEveryTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Minute)
		defer cancel()
		store := &departed{}

		require.NoError(t, event.Prune(ctx, store, event.PruneConfig{}, nil), "stopping is not a failure")

		assert.Equal(t, []time.Time{
			started, started.Add(10 * time.Minute), started.Add(20 * time.Minute),
		}, store.asked)
		assert.Equal(t, []time.Duration{time.Hour, time.Hour, time.Hour}, store.idle)
	})
}

// An operator is told when consumers went, and not on every beat that found
// none.
func TestOnlyAPruneThatFoundSomethingIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
		defer cancel()
		store := &departed{found: []int{0, 3, 0}}
		var written bytes.Buffer

		err := event.Prune(ctx, store, event.PruneConfig{Every: time.Minute, Idle: 5 * time.Minute},
			slog.New(slog.NewTextHandler(&written, nil)))

		require.NoError(t, err)
		assert.Equal(t, []time.Duration{5 * time.Minute, 5 * time.Minute, 5 * time.Minute}, store.idle)
		assert.Equal(t, 1, bytes.Count(written.Bytes(), []byte("\n")))
		assert.Contains(t, written.String(), "count=3")
	})
}

// The same error means two things: a store that broke is a failure to report,
// and one cut off by the console stopping is the stopping.
func TestAFailedPruneIsReportedUnlessTheConsoleIsStopping(t *testing.T) {
	gone := errors.New("redis is gone")

	err := event.Prune(t.Context(), &departed{err: gone}, event.PruneConfig{}, slog.New(slog.DiscardHandler))
	require.ErrorIs(t, err, gone)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopping := &departed{err: gone, before: cancel}
	assert.NoError(t, event.Prune(ctx, stopping, event.PruneConfig{}, slog.New(slog.DiscardHandler)))
}
