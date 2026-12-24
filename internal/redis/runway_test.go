package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func runwayStore(t *testing.T) *redisstore.RunwayStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewRunwayStore(client)
}

func holdFor(flight, runway string) contract.RunwayHold {
	return contract.RunwayHold{
		Facility: "CYOW", Runway: runway, FlightID: flight,
		Purpose: "departure", Until: time.Now().Add(2 * time.Minute),
	}
}

// The whole reason this store exists: two consoles clearing two aircraft onto
// one runway at the same moment must not both succeed.
func TestOnlyOneFlightHoldsARunway(t *testing.T) {
	store := runwayStore(t)

	standing, taken, err := store.Hold(t.Context(), holdFor("first", "07"))
	require.NoError(t, err)
	assert.True(t, taken)
	assert.Equal(t, "first", standing.FlightID)

	standing, taken, err = store.Hold(t.Context(), holdFor("second", "07"))
	require.NoError(t, err)
	assert.False(t, taken, "a runway already given away is not available")
	assert.Equal(t, "first", standing.FlightID, "and the refusal says who has it")
	assert.Equal(t, "departure", standing.Purpose)
}

// Both ends are one piece of concrete. An aircraft departing 07 and an aircraft
// landing 25 are on the same runway, and a store that keyed them separately
// would clear both.
func TestBothEndsOfARunwayAreOnePavement(t *testing.T) {
	store := runwayStore(t)
	_, taken, err := store.Hold(t.Context(), holdFor("departing", "07/25"))
	require.NoError(t, err)
	require.True(t, taken)

	arriving := holdFor("arriving", "25/07")
	arriving.Purpose = "arrival"
	standing, taken, err := store.Hold(t.Context(), arriving)
	require.NoError(t, err)
	assert.False(t, taken)
	assert.Equal(t, "departing", standing.FlightID)
}

// A reissued clearance and a reclaimed turn both re-take the same runway. An
// aircraft must never be refused by its own hold.
func TestTheHolderMayRetakeItsOwnRunway(t *testing.T) {
	store := runwayStore(t)
	_, taken, err := store.Hold(t.Context(), holdFor("only", "07"))
	require.NoError(t, err)
	require.True(t, taken)

	again := holdFor("only", "07")
	again.Purpose = "crossing"
	standing, taken, err := store.Hold(t.Context(), again)
	require.NoError(t, err)
	assert.True(t, taken)
	assert.Equal(t, "crossing", standing.Purpose, "and the extension is the newer one")
}

func TestReleaseFreesTheRunwayForSomebodyElse(t *testing.T) {
	store := runwayStore(t)
	_, _, err := store.Hold(t.Context(), holdFor("first", "07/25"))
	require.NoError(t, err)

	// Given back by the other end's name, which is the same concrete.
	require.NoError(t, store.Release(t.Context(), "CYOW", "25/07", "first"))

	standing, taken, err := store.Hold(t.Context(), holdFor("second", "07/25"))
	require.NoError(t, err)
	assert.True(t, taken)
	assert.Equal(t, "second", standing.FlightID)
}

// A withdrawn clearance releasing late must not free a runway that has since
// been given to somebody else.
func TestOnlyTheHolderCanRelease(t *testing.T) {
	store := runwayStore(t)
	_, _, err := store.Hold(t.Context(), holdFor("holder", "07"))
	require.NoError(t, err)

	require.NoError(t, store.Release(t.Context(), "CYOW", "07", "stranger"))

	standing, taken, err := store.Hold(t.Context(), holdFor("third", "07"))
	require.NoError(t, err)
	assert.False(t, taken)
	assert.Equal(t, "holder", standing.FlightID)
}

// A hold on 07 at one field says nothing about 07 at another.
func TestAHoldIsAboutOneFieldsPavement(t *testing.T) {
	store := runwayStore(t)
	_, _, err := store.Hold(t.Context(), holdFor("here", "07"))
	require.NoError(t, err)

	elsewhere := holdFor("there", "07")
	elsewhere.Facility = "CYYZ"
	_, taken, err := store.Hold(t.Context(), elsewhere)
	require.NoError(t, err)
	assert.True(t, taken)
}

// A console killed holding a runway never gives it back, so the hold has to be
// able to run out on its own.
func TestAnAbandonedHoldExpires(t *testing.T) {
	store := runwayStore(t)
	brief := holdFor("abandoned", "07")
	brief.Until = time.Now().Add(150 * time.Millisecond)
	_, taken, err := store.Hold(t.Context(), brief)
	require.NoError(t, err)
	require.True(t, taken)

	assert.Eventually(t, func() bool {
		_, taken, err := store.Hold(t.Context(), holdFor("next", "07"))
		return err == nil && taken
	}, 2*time.Second, 25*time.Millisecond)
}

func TestAHoldMustBeCompleteBeforeItIsTaken(t *testing.T) {
	store := runwayStore(t)
	for _, broken := range []contract.RunwayHold{
		{Runway: "07", FlightID: "f", Until: time.Now().Add(time.Minute)},
		{Facility: "CYOW", FlightID: "f", Until: time.Now().Add(time.Minute)},
		{Facility: "CYOW", Runway: "07", Until: time.Now().Add(time.Minute)},
		{Facility: "CYOW", Runway: "07", FlightID: "f"},
	} {
		_, taken, err := store.Hold(t.Context(), broken)
		assert.Error(t, err)
		assert.False(t, taken)
	}
}

// The place a departure lines up in is held apart from the runway: the one
// waiting there and the one rolling are on the same pavement, and only one
// can wait (#1229).
func TestALineUpSpotIsHeldApartFromThePavement(t *testing.T) {
	store := runwayStore(t)

	_, rolling, err := store.Hold(t.Context(), holdFor("rolling", "07/25"))
	require.NoError(t, err)
	require.True(t, rolling)
	_, waiting, err := store.Hold(t.Context(), holdFor("waiting", contract.LineUpSpot("25")))
	require.NoError(t, err)
	assert.True(t, waiting, "the spot is not the pavement")

	standing, second, err := store.Hold(t.Context(), holdFor("second", contract.LineUpSpot("25")))
	require.NoError(t, err)
	assert.False(t, second, "one aircraft waits there at a time")
	assert.Equal(t, "waiting", standing.FlightID)

	require.NoError(t, store.Release(t.Context(), "CYOW", contract.LineUpSpot("25"), "waiting"))
	_, second, err = store.Hold(t.Context(), holdFor("second", contract.LineUpSpot("25")))
	require.NoError(t, err)
	assert.True(t, second)
}
