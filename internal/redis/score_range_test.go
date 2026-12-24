package redis_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// onBothServers runs a test against the shared Redis and against the
// miniredis a standalone console starts for itself.
func onBothServers(t *testing.T, test func(*testing.T, *redisstore.Client)) {
	t.Helper()
	for name, addr := range map[string]string{"redis": redistest.Addr(), "miniredis": ""} {
		t.Run(name, func(t *testing.T) {
			client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: addr, Prefix: redistest.Prefix(t)})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			test(t, client)
		})
	}
}

// The earliest deadlines come first, one falling exactly now is due, and no
// more are read than were asked for.
func TestDueTimersAreReadEarliestFirstUpToTheLimit(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		store := redisstore.NewControllerTimerStore(client)
		now := time.Now().UTC().Truncate(time.Millisecond)
		for id, after := range map[string]time.Duration{"now": 0, "first": -2 * time.Second, "second": -time.Second, "later": time.Millisecond} {
			require.NoError(t, store.Schedule(t.Context(), timer("flight-a", id, now.Add(after))))
		}
		for limit, want := range map[int64][]string{2: {"first", "second"}, 32: {"first", "second", "now"}} {
			due, err := store.Due(t.Context(), now, limit)
			require.NoError(t, err)
			var ids []string
			for _, d := range due {
				ids = append(ids, d.ID)
			}
			assert.Equal(t, want, ids)
		}
	})
}

// A sweep releases what has waited until now, and nothing still waiting.
func TestASweepReachesOnlyTheTurnsWhoseWaitIsOver(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		store := redisstore.NewSequencerStore(client)
		now := time.Now().UTC().Truncate(time.Millisecond)
		for flightID, until := range map[string]time.Time{"over": now, "waiting": now.Add(time.Minute)} {
			_, err := store.Offer(t.Context(), flightID, 2, []byte(flightID), until, now.Add(-time.Second))
			require.NoError(t, err)
		}
		released, err := store.Sweep(t.Context(), now)
		require.NoError(t, err)
		require.Len(t, released, 1)
		assert.Equal(t, "over", string(released[0].Payload))
	})
}

// An event belongs to the latest session that began at or before it, and to
// the flight's first event where none had.
func TestAnEventBelongsToTheLatestSessionBegunByThen(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		store := redisstore.NewRecordingSessionStore(client, time.Hour)
		start := time.Now().UTC().Truncate(time.Millisecond)
		began := func(at time.Time) time.Time {
			t.Helper()
			session, err := store.Began(t.Context(), "flight-a", at)
			require.NoError(t, err)
			return session
		}
		assert.Equal(t, start, began(start), "no session has ended yet")
		for minutes := 1; minutes <= 3; minutes++ {
			require.NoError(t, store.Ended(t.Context(), "flight-a", start.Add(time.Duration(minutes)*time.Minute)))
		}
		assert.Equal(t, start, began(start.Add(time.Minute-time.Millisecond)))
		assert.Equal(t, start.Add(2*time.Minute), began(start.Add(2*time.Minute)), "at the moment it began")
		assert.Equal(t, start.Add(2*time.Minute), began(start.Add(3*time.Minute-time.Millisecond)))
		assert.Equal(t, start.Add(3*time.Minute), began(start.Add(time.Hour)))
	})
}

// The flights are listed with the one heard from last first.
func TestFlightsAreListedNewestFirst(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		store := redisstore.NewFlightStore(client, time.Hour)
		now := time.Now().UTC()
		for i := range 3 {
			require.NoError(t, store.Opened(t.Context(), fmt.Sprintf("flight-%d", i), "installation", 1,
				now.Add(time.Duration(i)*time.Second)))
		}
		records, err := store.List(t.Context())
		require.NoError(t, err)
		var ids []string
		for _, record := range records {
			ids = append(ids, record.ID)
		}
		assert.Equal(t, []string{"flight-2", "flight-1", "flight-0"}, ids)
	})
}

// A channel's load and its waits are read over the window asked for, both
// ends of it included.
func TestAChannelsWindowIncludesItsEnds(t *testing.T) {
	onBothServers(t, func(t *testing.T, client *redisstore.Client) {
		store := redisstore.NewOccupancyStore(client)
		const ground = contract.FrequencyHz(121_900_000)
		now := time.Now().UTC().Truncate(time.Millisecond)
		for id, ago := range map[string]time.Duration{
			"end": 0, "start": time.Minute, "before": time.Minute + time.Millisecond,
		} {
			require.NoError(t, store.Waited(t.Context(), ground, frequency.Site{}, id, now.Add(-ago), time.Second))
		}
		_, count, err := store.WaitedFor(t.Context(), ground, frequency.Site{}, time.Minute, now)
		require.NoError(t, err)
		assert.Equal(t, 2, count)

		require.NoError(t, store.Occupy(t.Context(), ground, frequency.Site{}, frequency.PilotHolder("a"), time.Now().Add(30*time.Second)))
		busy, err := store.Busy(t.Context(), ground, frequency.Site{}, time.Minute, time.Now().Add(30*time.Second))
		require.NoError(t, err)
		assert.InDelta(t, 0.5, busy, 0.05)
	})
}
