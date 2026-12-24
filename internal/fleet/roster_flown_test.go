package fleet

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// flownRoster is a roster that boarded one aircraft saved under epoch 1, and
// the Redis it is saved in.
func flownRoster(t *testing.T) (*roster, *redisstore.Client) {
	t.Helper()
	client := worldRedis(t)
	store, err := redisstore.NewAIAircraftStore(client, keptFor)
	require.NoError(t, err)
	r := newRoster(store, slog.New(slog.DiscardHandler))
	r.boarded(taxiing)
	r.carry(taxiing.FlightID, spawnedAs{Timetable: 7})
	written, err := store.Save(t.Context(), taxiing.FlightID, 1, []byte(`{}`), time.Now())
	require.NoError(t, err)
	require.True(t, written)
	return r, client
}

// What was kept of an aircraft that left goes with it, so the next console
// does not fly it on; but only the console holding the fleet may say it left.
// One that has lost it may be talking about an aircraft somebody else flies.
func TestAnAircraftThatLeftIsForgottenOnlyByTheFleetsHolder(t *testing.T) {
	for _, c := range []struct {
		name string
		take func(r *roster)
		kept bool
	}{
		{"the holder", func(r *roster) { r.take(gateway.Lease{Epoch: 1}) }, false},
		{"a console without the fleet", func(*roster) {}, true},
		{"one that gave it up", func(r *roster) { r.take(gateway.Lease{Epoch: 1}); r.giveUp() }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := flownRoster(t)
			c.take(r)
			// The operator's request that removed it may be over by now.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			r.left(ctx, taxiing.FlightID)

			assert.Empty(t, r.aircraft())
			_, carried := r.carried(taxiing.FlightID)
			assert.False(t, carried)
			kept, err := r.store.Kept(t.Context(), taxiing.FlightID)
			require.NoError(t, err)
			assert.Equal(t, c.kept, kept)
		})
	}
}

// An aircraft that left is off the roster even when Redis is not there to be
// told, or this console would save it again.
func TestAnAircraftThatLeftIsOffTheRosterWithoutRedis(t *testing.T) {
	r, client := flownRoster(t)
	r.take(gateway.Lease{Epoch: 1})
	require.NoError(t, client.Close())
	r.left(t.Context(), taxiing.FlightID)
	assert.Empty(t, r.aircraft())
	assert.True(t, r.Holding(), "one write that failed does not lose the fleet")
}
