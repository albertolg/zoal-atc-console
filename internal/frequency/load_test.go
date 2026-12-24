package frequency_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/frequency"
)

func TestBusyFractionIsTheUnionClippedToTheWindow(t *testing.T) {
	at := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	s := func(n int) time.Time { return at.Add(time.Duration(n) * time.Second) }
	from, to := s(0), s(100)

	assert.Zero(t, frequency.BusyFraction(nil, from, to))
	assert.InDelta(t, 0.2, frequency.BusyFraction([]frequency.Interval{{s(10), s(30)}}, from, to), 1e-9)
	// Two voices on top of each other count once.
	assert.InDelta(t, 0.3, frequency.BusyFraction([]frequency.Interval{{s(10), s(30)}, {s(20), s(40)}}, from, to), 1e-9)
	// A claim straddling the window counts only its inside.
	assert.InDelta(t, 0.15, frequency.BusyFraction([]frequency.Interval{{s(-50), s(5)}, {s(90), s(200)}}, from, to), 1e-9)
	// Touching claims merge; a claim wholly outside counts for nothing.
	assert.InDelta(t, 0.2, frequency.BusyFraction([]frequency.Interval{{s(0), s(10)}, {s(10), s(20)}, {s(300), s(400)}}, from, to), 1e-9)
	assert.Zero(t, frequency.BusyFraction([]frequency.Interval{{s(10), s(30)}}, to, from), "an inverted window")
}

func TestP95IsTheNearestRank(t *testing.T) {
	assert.Zero(t, frequency.P95(nil))
	assert.Equal(t, 3*time.Second, frequency.P95([]time.Duration{3 * time.Second}))
	var waits []time.Duration
	for i := 100; i >= 1; i-- {
		waits = append(waits, time.Duration(i)*time.Second)
	}
	assert.Equal(t, 95*time.Second, frequency.P95(waits), "unsorted in, the 95th of a hundred")
	assert.Equal(t, 100*time.Second, waits[0], "the caller's slice is left as it was")
	assert.Equal(t, 9*time.Second, frequency.P95([]time.Duration{time.Second, 2 * time.Second, 9 * time.Second}))
}
