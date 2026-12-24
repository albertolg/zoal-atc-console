package redis_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func beaconStore(t *testing.T) *redisstore.BeaconStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewBeaconStore(client)
}

// The whole reason this exists: two aircraft must not be squawking the same
// discrete code, whichever console cleared them.
func TestTwoFlightsNeverHoldOneCode(t *testing.T) {
	store := beaconStore(t)

	first, ok, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "1541", first, "a free preference is honoured")

	second, ok, err := store.Assign(t.Context(), "flight-2", "1541")
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, first, second, "the code was already held")
	assert.True(t, contract.DiscreteCode(second))
}

// A reissued clearance, a corrected readback and a recovered turn all ask
// again, and all three must get the code the pilot already wrote down.
func TestAFlightAskingAgainGetsItsOwnCode(t *testing.T) {
	store := beaconStore(t)

	first, _, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)

	for attempt := range 3 {
		// Asking with a different preference must not move a flight off the
		// code it already holds.
		again, ok, err := store.Assign(t.Context(), "flight-1", "0271")
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, first, again, "attempt %d handed out a second code", attempt)
	}
}

// Two console replicas clearing two aircraft at the same moment. Redis is the
// only thing that can decide this, which is why the decision is in Redis.
func TestTwoConsolesAllocatingAtOnceDoNotCollide(t *testing.T) {
	store := beaconStore(t)

	const flights = 64
	codes := make([]string, flights)
	var wait sync.WaitGroup
	for i := range flights {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			// Every one of them prefers the same code, which is the worst case
			// and the one a hash of a shared installation ID actually produces.
			code, ok, err := store.Assign(t.Context(), fmt.Sprintf("flight-%d", i), "1541")
			if err == nil && ok {
				codes[i] = code
			}
		}(i)
	}
	wait.Wait()

	seen := map[string]bool{}
	for i, code := range codes {
		require.NotEmpty(t, code, "flight %d got no code", i)
		assert.False(t, seen[code], "code %s was issued twice", code)
		seen[code] = true
	}
	assert.Len(t, seen, flights)
}

// A code nobody may be assigned is not a code the pool may hand out. Issuing
// one tells every radar in range that an ordinary flight is an emergency.
func TestReservedCodesAreNeverIssued(t *testing.T) {
	store := beaconStore(t)

	for code := range contract.ReservedCodes {
		assigned, ok, err := store.Assign(t.Context(), "flight-"+code, code)
		require.NoError(t, err)
		require.True(t, ok)
		assert.NotEqual(t, code, assigned, "%s means something on its own", code)
		assert.True(t, contract.DiscreteCode(assigned))
	}
}

// A cancelled clearance gives the code back, and the next aircraft may have it.
func TestAReleasedCodeIsIssuedAgain(t *testing.T) {
	store := beaconStore(t)

	code, _, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	require.NoError(t, store.Release(t.Context(), "flight-1", code))

	held, found, err := store.HeldBy(t.Context(), code)
	require.NoError(t, err)
	assert.False(t, found, "released, so nobody holds it: %s", held)

	next, ok, err := store.Assign(t.Context(), "flight-2", "1541")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, code, next)
}

// A release arriving after the code has moved on refers to an assignment that
// no longer stands, and must leave the aircraft that holds it alone.
func TestAStaleReleaseCannotFreeSomebodyElsesCode(t *testing.T) {
	store := beaconStore(t)

	code, _, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	require.NoError(t, store.Release(t.Context(), "flight-1", code))
	next, _, err := store.Assign(t.Context(), "flight-2", "1541")
	require.NoError(t, err)
	require.Equal(t, code, next)

	// The first flight's withdrawal, arriving late.
	require.NoError(t, store.Release(t.Context(), "flight-1", code))

	holder, found, err := store.HeldBy(t.Context(), code)
	require.NoError(t, err)
	require.True(t, found, "the second flight still holds its code")
	assert.Equal(t, "flight-2", holder)
}

// A release that names neither the flight nor the code would free whatever
// happened to be there.
func TestAReleaseMustNameWhatItIsReleasing(t *testing.T) {
	store := beaconStore(t)
	assert.Error(t, store.Release(t.Context(), "", "1541"))
	assert.Error(t, store.Release(t.Context(), "flight-1", ""))
}

// A preference that is not a code at all is not a reason to refuse anybody.
func TestAnUnusablePreferenceStillGetsACode(t *testing.T) {
	store := beaconStore(t)

	for _, preferred := range []string{"", "squawk", "99", "8888", "12345"} {
		code, ok, err := store.Assign(t.Context(), "flight-"+preferred, preferred)
		require.NoError(t, err)
		require.True(t, ok, "preference %q", preferred)
		assert.True(t, contract.DiscreteCode(code), "preference %q gave %q", preferred, code)
	}
}

// A long-haul flight squawks its code for longer than twelve hours, and a code
// given back while it is still squawking could go to a second aircraft.
func TestACodeOutlivesALongHaulFlight(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewBeaconStore(client)

	code, ok, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	require.True(t, ok)

	for _, key := range []string{client.Key("beacon") + ":code:" + code, client.Key("beacon") + ":flight:flight-1"} {
		left, err := client.Raw().PTTL(t.Context(), key).Result()
		require.NoError(t, err)
		assert.Greater(t, left, 20*time.Hour, key)
	}
}

// A console ending the session of an aircraft another console gave a code to
// finds the code by the flight, and nothing once it has gone back.
func TestAFlightsCodeIsFoundByTheFlight(t *testing.T) {
	store := beaconStore(t)

	_, held, err := store.Held(t.Context(), "ai:tt:1:20261128")
	require.NoError(t, err)
	assert.False(t, held, "a flight given nothing holds nothing")

	code, _, err := store.Assign(t.Context(), "ai:tt:1:20261128", "4412")
	require.NoError(t, err)
	found, held, err := store.Held(t.Context(), "ai:tt:1:20261128")
	require.NoError(t, err)
	require.True(t, held)
	assert.Equal(t, code, found)

	require.NoError(t, store.Release(t.Context(), "ai:tt:1:20261128", code))
	_, held, err = store.Held(t.Context(), "ai:tt:1:20261128")
	require.NoError(t, err)
	assert.False(t, held, "a released code is nobody's")
}

// A facility with every code it can reach in use has nothing to give, and
// says so rather than sharing one or failing the clearance.
func TestAFullPoolGivesNoCode(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewBeaconStore(client)
	pipe := client.Raw().Pipeline()
	for value := range 4096 {
		pipe.Set(t.Context(), client.Key("beacon")+fmt.Sprintf(":code:%04o", value), "somebody", time.Minute)
	}
	_, err := pipe.Exec(t.Context())
	require.NoError(t, err)

	code, ok, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, code)
	_, held, err := store.Held(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.False(t, held)

	// One given back is found, past the end of the pool and round again.
	require.NoError(t, store.Release(t.Context(), "somebody", "0021"))
	code, ok, err = store.Assign(t.Context(), "flight-1", "7601")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "0021", code)
}

// A flight whose code went to another aircraft no longer has it, whatever its
// own record says, and asking again gets it a different one.
func TestACodeAnotherFlightTookIsNotHeldByTheFirst(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewBeaconStore(client)
	code, _, err := store.Assign(t.Context(), "flight-1", "1541")
	require.NoError(t, err)
	require.NoError(t, client.Raw().Del(t.Context(), client.Key("beacon")+":code:"+code).Err())
	taken, _, err := store.Assign(t.Context(), "flight-2", code)
	require.NoError(t, err)
	require.Equal(t, code, taken)

	_, held, err := store.Held(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.False(t, held)
	again, ok, err := store.Assign(t.Context(), "flight-1", code)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotEqual(t, code, again)
}

func TestACodeRedisDidNotAnswerForIsNotAssigned(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewBeaconStore(client)
	_, ok, err := store.Assign(t.Context(), " ", "1541")
	require.Error(t, err, "a code for nobody would be held by nobody")
	assert.False(t, ok)

	require.NoError(t, client.Close())
	_, ok, err = store.Assign(t.Context(), "flight-1", "1541")
	require.Error(t, err)
	assert.False(t, ok)
	require.Error(t, store.Release(t.Context(), "flight-1", "1541"))
	_, _, err = store.HeldBy(t.Context(), "1541")
	require.Error(t, err)
	_, _, err = store.Held(t.Context(), "flight-1")
	require.Error(t, err)
}
