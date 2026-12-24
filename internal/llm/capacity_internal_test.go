package llm

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// asking starts one caller and reports, once, how its wait ended.
func asking(ctx context.Context, c *capacity, simulated bool) <-chan error {
	before := c.waiting(simulated) + c.inFlight()
	out := make(chan error, 1)
	go func() { out <- c.acquire(ctx, simulated) }()
	for c.waiting(simulated)+c.inFlight() == before {
		time.Sleep(time.Millisecond)
	}
	return out
}

func (c *capacity) waiting(simulated bool) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(*c.queue(simulated))
}

func (c *capacity) inFlight() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

func started(t *testing.T, call <-chan error, why string) {
	t.Helper()
	select {
	case err := <-call:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		require.Fail(t, "call did not start", why)
	}
}

func stillWaiting(t *testing.T, call <-chan error, why string) {
	t.Helper()
	select {
	case <-call:
		require.Fail(t, "call started", why)
	case <-time.After(30 * time.Millisecond):
	}
}

func TestAnAIAircraftNeverTakesTheLastPlace(t *testing.T) {
	c := newCapacity(2)
	started(t, asking(t.Context(), c, true), "the first has a place")
	second := asking(t.Context(), c, true)
	stillWaiting(t, second, "the last place is kept for a real pilot")
	started(t, asking(t.Context(), c, false), "a real pilot starts at once")

	c.release(false)
	stillWaiting(t, second, "the place is kept again")
	c.release(true)
	started(t, second, "the fleet's own place came free")
}

func TestARealPilotIsNextWhateverIsWaiting(t *testing.T) {
	for _, limit := range []int{1, 2} {
		c := newCapacity(limit)
		started(t, asking(t.Context(), c, true), "the fleet's place")
		if limit == 2 {
			started(t, asking(t.Context(), c, false), "the kept place")
		}
		fleet := asking(t.Context(), c, true)
		first := asking(t.Context(), c, false)
		second := asking(t.Context(), c, false)

		c.release(true)
		started(t, first, "asked after the AI aircraft, and goes before it")
		stillWaiting(t, second, "real pilots go in the order they asked")
		c.release(false)
		started(t, second, "the next real pilot")
		stillWaiting(t, fleet, "behind both")
		c.release(false)
		if limit == 1 {
			started(t, fleet, "the AI aircraft is served once nobody real waits")
		}
	}
}

func TestACallThatGaveUpHoldsNoPlace(t *testing.T) {
	c := newCapacity(1)
	started(t, asking(t.Context(), c, false), "the only place")
	ctx, cancel := context.WithCancel(t.Context())
	gone := asking(ctx, c, false)
	cancel()
	assert.ErrorIs(t, <-gone, context.Canceled)
	c.release(false)
	assert.Zero(t, c.inFlight())
	started(t, asking(t.Context(), c, true), "nothing was left holding the place")
}
