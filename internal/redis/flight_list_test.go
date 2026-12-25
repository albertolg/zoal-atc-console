package redis_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// exchanges counts the waits on Redis: one a command sent alone, and one a
// pipeline however many commands it carries.
type exchanges struct{ count atomic.Int64 }

func (e *exchanges) DialHook(next redisgo.DialHook) redisgo.DialHook { return next }

func (e *exchanges) ProcessHook(next redisgo.ProcessHook) redisgo.ProcessHook {
	return func(ctx context.Context, cmd redisgo.Cmder) error {
		e.count.Add(1)
		return next(ctx, cmd)
	}
}

func (e *exchanges) ProcessPipelineHook(next redisgo.ProcessPipelineHook) redisgo.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redisgo.Cmder) error {
		e.count.Add(1)
		return next(ctx, cmds)
	}
}

// At a simulated O'Hare the list held about 190 flights and was read for every
// pilot waiting to speak: one wait a flight left pilots a minute late reading
// back.
func TestAListOfFlightsIsNotAWaitAFlight(t *testing.T) {
	store, client := flightRecordStore(t, time.Hour)
	for i := range 40 {
		require.NoError(t, store.Observe(t.Context(), flight.Observation{
			FlightID: fmt.Sprintf("AAL%d", i), ObservedAt: time.Now()}))
	}
	waits := &exchanges{}
	client.Raw().AddHook(waits)

	listed, err := store.List(t.Context())
	require.NoError(t, err)
	assert.Len(t, listed, 40)
	// The expiry, the index, every record together, and at most a new
	// connection's greeting.
	assert.Less(t, waits.count.Load(), int64(10))
}
