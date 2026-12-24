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

func stripStore(t *testing.T) *redisstore.StripStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStripStore(client)
}

var issuedAt = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func stripFor(clearance string, at time.Time) contract.Strip {
	return contract.Strip{
		FlightID: "flight-1", Facility: "CYOW", Callsign: "ACA123", IFR: true,
		DestinationICAO: "CYYZ", Destination: "Toronto Lester B Pearson Intl",
		Route: "DCT PLYMH", AltitudeFt: 23000, SquawkCode: "1541",
		ClearanceID: clearance, IssuedBy: "CYOW_DEL", IssuedAt: at,
	}
}

// The whole point: what Delivery issued is readable by a position that is not
// Delivery, without either of them knowing about the other.
func TestAPostedClearanceIsReadableByAnybody(t *testing.T) {
	store := stripStore(t)

	posted, err := store.Post(t.Context(), stripFor("cx-1", issuedAt))
	require.NoError(t, err)
	assert.True(t, posted)

	strip, found, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "1541", strip.SquawkCode)
	assert.Equal(t, 23000, strip.AltitudeFt)
	assert.Equal(t, "CYYZ", strip.DestinationICAO)
	assert.True(t, strip.Cleared())
}

// A flight nobody has cleared has no strip, which is a different answer from an
// empty one.
func TestAFlightWithNoClearanceHasNoStrip(t *testing.T) {
	store := stripStore(t)

	_, found, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.False(t, found)
}

// An amendment replaces the strip rather than adding to it. One flight has one
// clearance, and "what is this aircraft cleared to do?" has one answer.
func TestAnAmendmentReplacesTheStrip(t *testing.T) {
	store := stripStore(t)
	require.NoError(t, mustPost(t, store, stripFor("cx-1", issuedAt)))

	amended := stripFor("cx-2", issuedAt.Add(time.Minute))
	amended.AltitudeFt = 15000
	amended.Amended = true
	require.NoError(t, mustPost(t, store, amended))

	strip, found, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "cx-2", strip.ClearanceID)
	assert.Equal(t, 15000, strip.AltitudeFt)
	assert.True(t, strip.Amended)
}

// Two consoles work one flight through a handover and the overtaken one can
// still finish a turn. Its clearance is real and it is old, and putting it back
// on the board would reinstate a level the aircraft is no longer cleared to.
func TestAnOvertakenConsoleCannotReinstateItsClearance(t *testing.T) {
	store := stripStore(t)

	amended := stripFor("cx-2", issuedAt.Add(time.Minute))
	amended.AltitudeFt = 15000
	require.NoError(t, mustPost(t, store, amended))

	posted, err := store.Post(t.Context(), stripFor("cx-1", issuedAt))
	require.NoError(t, err)
	assert.False(t, posted, "a clearance issued earlier does not replace a later one")

	strip, _, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.Equal(t, 15000, strip.AltitudeFt)
}

// The same turn arriving twice is the ordinary case here: every stream delivers
// at least once, and a reclaimed turn republishes what it committed.
func TestPostingTheSameClearanceTwiceIsTheSameStrip(t *testing.T) {
	store := stripStore(t)
	require.NoError(t, mustPost(t, store, stripFor("cx-1", issuedAt)))

	posted, err := store.Post(t.Context(), stripFor("cx-1", issuedAt))
	require.NoError(t, err)
	assert.True(t, posted, "a strip is idempotent, not a lease somebody else could hold")
}

// A cancelled clearance leaves the board.
func TestAWithdrawnClearanceIsGone(t *testing.T) {
	store := stripStore(t)
	require.NoError(t, mustPost(t, store, stripFor("cx-1", issuedAt)))

	require.NoError(t, store.Withdraw(t.Context(), "flight-1", "cx-1"))

	_, found, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	assert.False(t, found)
}

// A withdrawal arriving after an amendment is about a clearance that no longer
// stands. Letting it through would leave an aircraft flying a clearance the
// board says it does not have.
func TestAWithdrawalCannotRemoveAClearanceItDoesNotName(t *testing.T) {
	store := stripStore(t)
	require.NoError(t, mustPost(t, store, stripFor("cx-2", issuedAt.Add(time.Minute))))

	require.NoError(t, store.Withdraw(t.Context(), "flight-1", "cx-1"))

	strip, found, err := store.Strip(t.Context(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "cx-2", strip.ClearanceID)
}

// Withdrawing what is not there is not an error. The clearance the caller means
// to remove is already gone, which is the outcome it wanted.
func TestWithdrawingNothingIsNotAnError(t *testing.T) {
	store := stripStore(t)
	assert.NoError(t, store.Withdraw(t.Context(), "flight-1", "cx-1"))
}

// A withdrawal naming no clearance would remove whatever happened to be there,
// including one issued after it.
func TestAWithdrawalMustNameItsClearance(t *testing.T) {
	store := stripStore(t)
	assert.Error(t, store.Withdraw(t.Context(), "flight-1", ""))
}

// A strip with nothing to fence on would replace anything, and one with no
// facility could be read as authority at an airport that did not issue it.
func TestAStripWithoutItsIdentityIsRefused(t *testing.T) {
	store := stripStore(t)
	for name, strip := range map[string]contract.Strip{
		"no flight":    {Facility: "CYOW", ClearanceID: "cx-1", IssuedAt: issuedAt},
		"no facility":  {FlightID: "flight-1", ClearanceID: "cx-1", IssuedAt: issuedAt},
		"no clearance": {FlightID: "flight-1", Facility: "CYOW", IssuedAt: issuedAt},
		"no time":      {FlightID: "flight-1", Facility: "CYOW", ClearanceID: "cx-1"},
	} {
		_, err := store.Post(t.Context(), strip)
		assert.Error(t, err, "%s should not be postable", name)
	}
}

func mustPost(t *testing.T, store *redisstore.StripStore, strip contract.Strip) error {
	t.Helper()
	posted, err := store.Post(t.Context(), strip)
	require.NoError(t, err)
	require.True(t, posted)
	return nil
}

// A long-haul flight is still flying its clearance twelve hours after it was
// issued, and every position on the way works from the strip. Six hours took
// a CYYZ-KLAX arrival off the board before Los Angeles Center could clear it
// down.
func TestAStripOutlivesALongHaulFlight(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewStripStore(client)

	_, err = store.Post(t.Context(), stripFor("cx-1", issuedAt))
	require.NoError(t, err)

	left, err := client.Raw().PTTL(t.Context(), client.Key("clearance-strip", "flight-1")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 20*time.Hour)
}
