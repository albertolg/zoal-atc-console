package main

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// roundTrips counts how often Redis is asked and waited for.
type roundTrips struct{ asked atomic.Int64 }

func (*roundTrips) DialHook(next redisgo.DialHook) redisgo.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (r *roundTrips) ProcessHook(next redisgo.ProcessHook) redisgo.ProcessHook {
	return func(ctx context.Context, cmd redisgo.Cmder) error {
		r.asked.Add(1)
		return next(ctx, cmd)
	}
}

func (r *roundTrips) ProcessPipelineHook(next redisgo.ProcessPipelineHook) redisgo.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redisgo.Cmder) error {
		r.asked.Add(1)
		return next(ctx, cmds)
	}
}

// Every transmission, and every acknowledgement of one, waits for the list of
// flights, and the acknowledgements are read by one goroutine. Asking Redis
// twice for each flight held calls back for 40 to 60 seconds at a simulated
// O'Hare (25 December 2026).
func TestListingFlightsAsksRedisAsOftenForManyAsForOne(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	c := &console{redis: client, cfg: config{Instance: "console-a"}}
	flights, ownership, err := c.flights()
	require.NoError(t, err)

	projected, plans := redisstore.NewFlightStore(client, 0), redisstore.NewFlightPlanStore(client, 0)
	now := time.Now().UTC()
	board := func(id string) {
		require.NoError(t, projected.Observe(t.Context(), flight.Observation{FlightID: id, Callsign: "N1", ObservedAt: now}))
		_, err := ownership.Claim(t.Context(), id)
		require.NoError(t, err)
		require.NoError(t, plans.Save(t.Context(), flightplan.Plan{FlightID: id, Callsign: "ACA" + id,
			Origin: "CYOW", Destination: "CYYZ", FiledAt: now}))
	}
	var trips roundTrips
	client.Raw().AddHook(&trips)
	list := func() ([]flight.Record, int64) {
		before := trips.asked.Load()
		records, err := flights.List(t.Context())
		require.NoError(t, err)
		return records, trips.asked.Load() - before
	}

	board("0")
	list() // opens the connection
	_, forOne := list()
	for i := range 60 {
		board(fmt.Sprint(i + 1))
	}
	records, forMany := list()

	require.Len(t, records, 61)
	assert.Equal(t, forOne, forMany)
	for _, record := range records {
		alone, found, err := flights.Get(t.Context(), record.ID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, alone, record, "the list says of a flight what is said of it alone")
		assert.True(t, record.Connected)
		assert.Equal(t, "ACA"+record.ID, record.Callsign)
	}
}
