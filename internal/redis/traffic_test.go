package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func trafficStore(t *testing.T) *redisstore.TrafficStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewTrafficStore(client)
}

func TestANewerParticipantReplacesAnOlderOneButNotTheReverse(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	store := trafficStore(t)

	p1 := traffic.Participant{
		FlightID:   "a",
		Callsign:   "N1",
		ObservedAt: t0,
		State:      traffic.State{LatDeg: 45},
	}
	kept, err := store.PutParticipant(ctx, p1)
	require.NoError(t, err)
	assert.True(t, kept)

	p2 := traffic.Participant{
		FlightID:   "a",
		Callsign:   "N1",
		ObservedAt: t0.Add(-time.Second),
		State:      traffic.State{LatDeg: 46},
	}
	kept, err = store.PutParticipant(ctx, p2)
	require.NoError(t, err)
	assert.False(t, kept)

	p3 := traffic.Participant{
		FlightID:   "a",
		Callsign:   "N1",
		ObservedAt: t0.Add(time.Second),
		State:      traffic.State{LatDeg: 47},
	}
	kept, err = store.PutParticipant(ctx, p3)
	require.NoError(t, err)
	assert.True(t, kept)

	participants, err := store.Participants(ctx, t0.Add(2*time.Second), 15*time.Second)
	require.NoError(t, err)
	assert.Len(t, participants, 1)
	assert.Equal(t, 47.0, participants[0].State.LatDeg)

	p4 := traffic.Participant{
		FlightID:   "",
		Callsign:   "N1",
		ObservedAt: t0.Add(time.Second),
		State:      traffic.State{LatDeg: 48},
	}
	kept, err = store.PutParticipant(ctx, p4)
	require.NoError(t, err)
	assert.False(t, kept)
}

func TestOnlyFreshParticipantsAreListed(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	store := trafficStore(t)

	p1 := traffic.Participant{
		FlightID:   "a",
		Callsign:   "N1",
		ObservedAt: t0,
		State:      traffic.State{LatDeg: 45},
	}
	kept, err := store.PutParticipant(ctx, p1)
	require.NoError(t, err)
	assert.True(t, kept)

	p2 := traffic.Participant{
		FlightID:   "b",
		Callsign:   "N2",
		ObservedAt: t0.Add(-time.Minute),
		State:      traffic.State{LatDeg: 46},
	}
	kept, err = store.PutParticipant(ctx, p2)
	require.NoError(t, err)
	assert.True(t, kept)

	participants, err := store.Participants(ctx, t0, 15*time.Second)
	require.NoError(t, err)
	assert.Len(t, participants, 1)
	assert.Equal(t, "a", participants[0].FlightID)

	participants, err = store.Participants(ctx, t0, 2*time.Minute)
	require.NoError(t, err)
	assert.Len(t, participants, 2)
	assert.Equal(t, "a", participants[0].FlightID)
	assert.Equal(t, "b", participants[1].FlightID)
}

// The Redis ledger answers as the in-process one does, so the publisher's tests
// against the in-process one hold for both.
func TestTrafficLedgerAgreesWithTheMemoryLedger(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	ledgers := map[string]traffic.Ledger{"redis": redisstore.NewTrafficLedgerStore(client), "memory": traffic.NewMemoryLedger()}
	t0 := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)

	for name, l := range ledgers {
		t.Run(name, func(t *testing.T) {
			plan, due, err := l.Frame(ctx, "alpha", t0, 500*time.Millisecond,
				[]traffic.Version{{ID: "ai:1", At: 100}, {ID: "participant:b"}})
			require.NoError(t, err)
			require.True(t, due)
			assert.Equal(t, []string{"ai:1", "participant:b"}, plan.Send)
			assert.Empty(t, plan.Removed)

			_, due, err = l.Frame(ctx, "alpha", t0.Add(100*time.Millisecond), 500*time.Millisecond, nil)
			require.NoError(t, err)
			assert.False(t, due, "a second frame inside the interval")

			seqs, err := l.Relayed(ctx, []string{"alpha", "charlie"}, "participant:c")
			require.NoError(t, err)
			assert.Equal(t, []uint64{plan.Seq + 1, 1}, seqs, "each cockpit's own sequence, in order")
			seq := seqs[0]
			seqs, err = l.Relayed(ctx, nil, "participant:c")
			require.NoError(t, err)
			assert.Empty(t, seqs, "nobody near")

			plan, due, err = l.Frame(ctx, "alpha", t0.Add(time.Second), 500*time.Millisecond,
				[]traffic.Version{{ID: "ai:1", At: 100}, {ID: "participant:c"}, {ID: "ai:2", At: 7}})
			require.NoError(t, err)
			require.True(t, due)
			assert.Equal(t, []string{"ai:2"}, plan.Send, "only what the cockpit does not hold")
			assert.Equal(t, []string{"participant:b"}, plan.Removed)
			assert.Equal(t, seq+1, plan.Seq)

			plan, _, err = l.Frame(ctx, "alpha", t0.Add(2*time.Second), 500*time.Millisecond,
				[]traffic.Version{{ID: "ai:1", At: 101}, {ID: "participant:c"}, {ID: "ai:2", At: 7}})
			require.NoError(t, err)
			assert.Equal(t, []string{"ai:1"}, plan.Send, "a new sample")

			due, err = l.RelayDue(ctx, "bravo", t0, 450*time.Millisecond)
			require.NoError(t, err)
			assert.True(t, due)
			due, err = l.RelayDue(ctx, "bravo", t0.Add(200*time.Millisecond), 450*time.Millisecond)
			require.NoError(t, err)
			assert.False(t, due)
			due, err = l.RelayDue(ctx, "bravo", t0.Add(500*time.Millisecond), 450*time.Millisecond)
			require.NoError(t, err)
			assert.True(t, due)
		})
	}
}

// Somebody long gone is taken out of the store, and one only briefly quiet is
// kept for when it is heard again.
func TestAParticipantLongGoneIsForgotten(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewTrafficStore(client)
	now := time.Now().UTC().Truncate(time.Millisecond)
	for id, ago := range map[string]time.Duration{"gone": 11 * time.Second, "quiet": 5 * time.Second, "fresh": 0} {
		_, err := store.PutParticipant(t.Context(), traffic.Participant{FlightID: id, ObservedAt: now.Add(-ago)})
		require.NoError(t, err)
	}
	applied, err := store.PutParticipant(t.Context(), traffic.Participant{ObservedAt: now})
	require.NoError(t, err)
	assert.False(t, applied, "nobody in particular is not traffic")

	participants, err := store.Participants(t.Context(), now, time.Second)
	require.NoError(t, err)
	require.Len(t, participants, 1)
	assert.Equal(t, "fresh", participants[0].FlightID)
	kept, err := client.Raw().HKeys(t.Context(), client.Key("traffic", "participants")).Result()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"quiet", "fresh"}, kept)
}

// A flight taken out of the picture is gone at once, and the others stay.
func TestARemovedParticipantIsGoneAtOnce(t *testing.T) {
	store := trafficStore(t)
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		_, err := store.PutParticipant(t.Context(), traffic.Participant{FlightID: id, ObservedAt: now})
		require.NoError(t, err)
	}
	require.NoError(t, store.RemoveParticipant(t.Context(), "a"))
	left, err := store.Participants(t.Context(), now, time.Minute)
	require.NoError(t, err)
	require.Len(t, left, 1)
	assert.Equal(t, "b", left[0].FlightID)
}
