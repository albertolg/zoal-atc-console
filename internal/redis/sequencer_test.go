package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func sequencer(t *testing.T) *redisstore.SequencerStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewSequencerStore(client)
}

func ordinals(released []routing.Released) []uint64 {
	out := make([]uint64, 0, len(released))
	for _, turn := range released {
		out = append(out, turn.Ordinal)
	}
	return out
}

// Transcription of different turns finishes concurrently and out of order. What
// a controller hears has to be what the pilot said, in the order they said it.
func TestTurnsReachTheControllerInTheOrderTheyWereSpoken(t *testing.T) {
	s := sequencer(t)
	patient := time.Now().Add(time.Hour)

	released, err := s.Offer(t.Context(), "flight-1", 3, []byte("third"), patient, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "the third turn must wait for the two before it")

	released, err = s.Offer(t.Context(), "flight-1", 2, []byte("second"), patient, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "still nothing, the first has not arrived")

	released, err = s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uint64{1, 2, 3}, ordinals(released),
		"the arrival that closed the gap releases everything behind it, in order")
	assert.Equal(t, "first", string(released[0].Payload))
	assert.Equal(t, "third", string(released[2].Payload))
}

func TestAReplayedTurnIsNotReleasedTwice(t *testing.T) {
	s := sequencer(t)
	patient := time.Now().Add(time.Hour)

	released, err := s.Offer(t.Context(), "flight-1", 1, []byte("hello"), patient, time.Now())
	require.NoError(t, err)
	require.Equal(t, []uint64{1}, ordinals(released))

	// At-least-once delivery means the same turn arrives again. A controller
	// hearing a pilot twice would act on it twice.
	released, err = s.Offer(t.Context(), "flight-1", 1, []byte("hello"), patient, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released)
}

// A turn that never transcribes must not mute the pilot for the rest of the
// flight. Waiting is right; waiting forever is not.
func TestAMissingTurnStopsBlockingTheOnesBehindIt(t *testing.T) {
	s := sequencer(t)
	expired := time.Now().Add(-time.Minute)

	released, err := s.Offer(t.Context(), "flight-1", 2, []byte("second"), expired, time.Now())
	require.NoError(t, err)
	require.Empty(t, released)

	// Before its deadline nothing is given up on, even under a sweep.
	released, err = s.Sweep(t.Context(), expired.Add(-time.Minute))
	require.NoError(t, err)
	assert.Empty(t, released, "a turn that is merely slow must not be skipped")

	released, err = s.Sweep(t.Context(), time.Now())
	require.NoError(t, err)
	require.Equal(t, []uint64{2}, ordinals(released))
	assert.Equal(t, []uint64{1}, released[0].Skipped,
		"the turn the pilot said that nobody heard is worth naming")

	released, err = s.Assigned(t.Context(), "flight-1", 2, time.Now())
	require.NoError(t, err)
	require.Empty(t, released)

	// And ordering resumes from there rather than starting over.
	released, err = s.Offer(t.Context(), "flight-1", 3, []byte("third"), time.Now().Add(time.Hour), time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uint64{3}, ordinals(released))
}

// A console that is handed a turn and fails before publishing it — a crash,
// or one refused write — must not lose it. The transcript is redelivered, and
// it used to find its ordinal already released and nothing left to release.
func TestATurnReleasedAndNeverAssignedIsReleasedAgain(t *testing.T) {
	s := sequencer(t)
	clock := time.Now()
	patient := clock.Add(time.Hour)

	released, err := s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, clock)
	require.NoError(t, err)
	require.Equal(t, []uint64{1}, ordinals(released))

	// The console carrying it is still inside its time: nobody else is
	// handed it, and the redelivered transcript releases nothing.
	released, err = s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, clock)
	require.NoError(t, err)
	assert.Empty(t, released)

	// It never says it was assigned.
	clock = clock.Add(31 * time.Second)
	released, err = s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, clock)
	require.NoError(t, err)
	require.Equal(t, []uint64{1}, ordinals(released), "the pilot's turn was lost")
	assert.Equal(t, "first", string(released[0].Payload))

	// A sweep finds it as well, for a console whose transcript was already
	// acknowledged.
	clock = clock.Add(31 * time.Second)
	released, err = s.Sweep(t.Context(), clock)
	require.NoError(t, err)
	assert.Equal(t, []uint64{1}, ordinals(released))

	released, err = s.Assigned(t.Context(), "flight-1", 1, clock)
	require.NoError(t, err)
	assert.Empty(t, released)
	clock = clock.Add(time.Hour)
	released, err = s.Sweep(t.Context(), clock)
	require.NoError(t, err)
	assert.Empty(t, released, "assigned, and never released again")
}

// Two consoles releasing one flight's turns publish them to a controller in
// the order they were spoken: the turn after a run another console is still
// publishing waits for that console to finish, and goes to it.
func TestATurnBehindARunBeingPublishedWaitsForIt(t *testing.T) {
	s := sequencer(t)
	patient := time.Now().Add(time.Hour)

	released, err := s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, time.Now())
	require.NoError(t, err)
	require.Equal(t, []uint64{1}, ordinals(released))

	released, err = s.Offer(t.Context(), "flight-1", 2, []byte("second"), patient, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "published before the first, on another console")

	released, err = s.Assigned(t.Context(), "flight-1", 1, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uint64{2}, ordinals(released))
	released, err = s.Assigned(t.Context(), "flight-1", 2, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released)
}

func TestOneFlightsGapDoesNotHoldUpAnother(t *testing.T) {
	s := sequencer(t)
	patient := time.Now().Add(time.Hour)

	released, err := s.Offer(t.Context(), "flight-1", 2, []byte("waiting"), patient, time.Now())
	require.NoError(t, err)
	require.Empty(t, released)

	released, err = s.Offer(t.Context(), "flight-2", 1, []byte("talking"), patient, time.Now())
	require.NoError(t, err)
	assert.Equal(t, []uint64{1}, ordinals(released))
}

// Nothing is left indexed once a flight is caught up, or every sweep would
// walk every flight that had ever spoken.
func TestACaughtUpFlightIsNotSweptAgain(t *testing.T) {
	s := sequencer(t)

	released, err := s.Offer(t.Context(), "flight-1", 1, []byte("one"), time.Now().Add(-time.Hour), time.Now())
	require.NoError(t, err)
	require.Equal(t, []uint64{1}, ordinals(released))

	released, err = s.Sweep(t.Context(), time.Now())
	require.NoError(t, err)
	assert.Empty(t, released)
}

// A turn that will never be transcribed must stop holding up the one behind it.
//
// Observed in the sim: a pilot typed, the turn took ordinal 8, and ordinals
// below it never produced a transcript — so the typed words waited out the full
// gap tolerance before anybody heard them. Thirty-five seconds, for a failure
// the console already knew about.
func TestAnAbandonedTurnReleasesWhatWasBehindIt(t *testing.T) {
	store := sequencer(t)

	// The second turn arrives first and waits for the one before it.
	released, err := store.Offer(t.Context(), "flight-1", 2, []byte(`{"turn":"two"}`),
		time.Now().Add(time.Hour), time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "it is not its turn yet")

	// The first is refused outright, and says so.
	released, err = store.Abandon(t.Context(), "flight-1", 1, time.Now())
	require.NoError(t, err)
	require.Len(t, released, 1, "the turn behind it should be free immediately")
	assert.Equal(t, uint64(2), released[0].Ordinal)
	assert.JSONEq(t, `{"turn":"two"}`, string(released[0].Payload))
}

// Abandoning out of order must not release the turns before it, which may still
// be in flight. The mark is passed over when the run reaches it, not before.
func TestAbandoningOutOfOrderDoesNotSkipAheadOfALiveTurn(t *testing.T) {
	store := sequencer(t)

	_, err := store.Offer(t.Context(), "flight-1", 3, []byte(`{"turn":"three"}`), time.Now().Add(time.Hour), time.Now())
	require.NoError(t, err)

	// Turn 2 failed; turn 1 is still being transcribed.
	released, err := store.Abandon(t.Context(), "flight-1", 2, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "turn one may still arrive, and turn three is behind it")

	// It does, and now the whole run goes.
	released, err = store.Offer(t.Context(), "flight-1", 1, []byte(`{"turn":"one"}`), time.Now().Add(time.Hour), time.Now())
	require.NoError(t, err)
	require.Len(t, released, 2)
	assert.Equal(t, uint64(1), released[0].Ordinal)
	assert.Equal(t, uint64(3), released[1].Ordinal, "past the one that will never come")
}

// A refusal that loses a race with the turn it was about changes nothing. The
// turn itself outranks a report that it failed.
func TestATurnThatArrivedAnywayOutranksItsRefusal(t *testing.T) {
	store := sequencer(t)

	released, err := store.Offer(t.Context(), "flight-1", 1, []byte(`{"turn":"one"}`), time.Now().Add(time.Hour), time.Now())
	require.NoError(t, err)
	require.Len(t, released, 1)

	released, err = store.Abandon(t.Context(), "flight-1", 1, time.Now())
	require.NoError(t, err)
	assert.Empty(t, released, "already released, and not released twice")
}

// A turn with no place in the order would be parked where nothing reaches it.
func TestATurnWithNoPlaceInTheOrderIsRefused(t *testing.T) {
	s := sequencer(t)
	now := time.Now()
	for _, turn := range []struct {
		flight  string
		ordinal uint64
	}{{" ", 1}, {"flight-1", 0}} {
		_, err := s.Offer(t.Context(), turn.flight, turn.ordinal, []byte("words"), now, now)
		require.Error(t, err)
		_, err = s.Assigned(t.Context(), turn.flight, turn.ordinal, now)
		require.Error(t, err)
		_, err = s.Abandon(t.Context(), turn.flight, turn.ordinal, now)
		require.Error(t, err)
	}
	released, err := s.Sweep(t.Context(), now.Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, released)
}

// Of a run handed out and partly published, only the rest goes again.
func TestOnlyTheUnassignedPartOfARunIsReleasedAgain(t *testing.T) {
	s := sequencer(t)
	clock := time.Now()
	patient := clock.Add(time.Hour)
	for ordinal, words := range map[uint64]string{2: "second", 3: "third"} {
		_, err := s.Offer(t.Context(), "flight-1", ordinal, []byte(words), patient, clock)
		require.NoError(t, err)
	}
	released, err := s.Offer(t.Context(), "flight-1", 1, []byte("first"), patient, clock)
	require.NoError(t, err)
	require.Equal(t, []uint64{1, 2, 3}, ordinals(released))
	_, err = s.Assigned(t.Context(), "flight-1", 1, clock)
	require.NoError(t, err)

	released, err = s.Sweep(t.Context(), clock.Add(31*time.Second))
	require.NoError(t, err)
	assert.Equal(t, []uint64{2, 3}, ordinals(released))
}

// The turn has to be read again, so a Redis that did not take it is an error.
func TestATurnRedisDidNotTakeIsAnError(t *testing.T) {
	client, _ := redisClients(t)
	s := redisstore.NewSequencerStore(client)
	require.NoError(t, client.Close())
	now := time.Now()
	_, err := s.Offer(t.Context(), "flight-1", 1, []byte("words"), now, now)
	require.ErrorContains(t, err, "flight-1")
	_, err = s.Sweep(t.Context(), now)
	require.Error(t, err)
}
