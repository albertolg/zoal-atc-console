package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func controllerTimerStore(t *testing.T) *redisstore.ControllerTimerStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewControllerTimerStore(client)
}

func timer(flight, id string, deadline time.Time) activation.Timer {
	return activation.Timer{
		FlightID: flight, Role: contract.RoleGround, ID: id,
		Kind: "ground.readback_overdue", Deadline: deadline,
	}
}

func TestATimerComesDueWithWhatTheControllerCalledIt(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, store.Schedule(t.Context(), timer("flight-a", "tx:readback", now.Add(-time.Second))))
	require.NoError(t, store.Schedule(t.Context(), timer("flight-b", "tx:readback", now.Add(time.Hour))))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, due, 1, "only the deadline that has passed is due")
	assert.Equal(t, "flight-a", due[0].FlightID)
	assert.Equal(t, contract.RoleGround, due[0].Role)
	assert.Equal(t, "tx:readback", due[0].ID)
	assert.Equal(t, "ground.readback_overdue", due[0].Kind)
}

// A controller rescheduling its own timer means "this one, later". Two entries
// would ask the pilot twice.
func TestReschedulingReplacesTheDeadlineRatherThanAddingOne(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC()
	require.NoError(t, store.Schedule(t.Context(), timer("flight-a", "tx:readback", now.Add(-time.Minute))))
	require.NoError(t, store.Schedule(t.Context(), timer("flight-a", "tx:readback", now.Add(time.Hour))))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Empty(t, due, "the later deadline is the one that stands")
}

func TestACancelledTimerNeverComesDue(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC()
	scheduled := timer("flight-a", "tx:readback", now.Add(-time.Minute))
	require.NoError(t, store.Schedule(t.Context(), scheduled))
	require.NoError(t, store.Cancel(t.Context(), scheduled))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Empty(t, due)
}

// Due leaves the timer in place: a console that dies between reading it and
// publishing the input has to fire it again rather than lose it.
func TestADueTimerStaysUntilItIsCleared(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC()
	fired := timer("flight-a", "tx:readback", now.Add(-time.Minute))
	require.NoError(t, store.Schedule(t.Context(), fired))

	first, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, first, 1)
	again, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, again, 1, "reading a due timer must not consume it")

	require.NoError(t, store.Clear(t.Context(), fired))
	cleared, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Empty(t, cleared)
}

// Two controllers' timers for one flight are two timers, and one flight's timer
// is not another's.
func TestTimersAreIdentifiedByRoleFlightAndName(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC()
	ground := timer("flight-a", "tx:readback", now.Add(-time.Minute))
	tower := ground
	tower.Role = contract.RoleTower
	tower.Kind = "tower.readback_overdue"
	other := ground
	other.FlightID = "flight-b"

	require.NoError(t, store.Schedule(t.Context(), ground))
	require.NoError(t, store.Schedule(t.Context(), tower))
	require.NoError(t, store.Schedule(t.Context(), other))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Len(t, due, 3)

	require.NoError(t, store.Clear(t.Context(), ground))
	left, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Len(t, left, 2, "clearing one controller's timer leaves the others")
}

func TestATimerNeedsAFlightARoleAndAName(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC()
	for _, broken := range []activation.Timer{
		{Role: contract.RoleGround, ID: "x", Deadline: now},
		{FlightID: "flight-a", ID: "x", Deadline: now},
		{FlightID: "flight-a", Role: contract.RoleGround, Deadline: now},
		{FlightID: "flight-a", Role: contract.RoleGround, ID: "x"},
	} {
		assert.Error(t, store.Schedule(t.Context(), broken))
	}
}

// A timer comes back armed at the turn it was set at. Without it every
// deadline about the pilot asked "have they ever spoken?" rather than "have
// they spoken since?", and a readback reminder was silenced for good.
func TestATimerRemembersTheTurnItWasArmedAt(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	armed := timer("flight-a", "tx:readback", now.Add(-time.Second))
	armed.ArmedAtTurn = 5
	require.NoError(t, store.Schedule(t.Context(), armed))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, uint64(5), due[0].ArmedAtTurn)
}

// Outcomes reach activation through a consumer group, and with two consoles
// they are applied in whatever order they are read. A cancellation applied
// before the outcome that set the timer must not let that outcome set it again.
func TestAnOlderOutcomeCannotBringBackACancelledTimer(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	set := timer("flight-a", "tx:readback", now.Add(-time.Second))
	set.Version = 4
	cancelled := set
	cancelled.Version = 5
	require.NoError(t, store.Cancel(t.Context(), cancelled))
	require.NoError(t, store.Schedule(t.Context(), set))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Empty(t, due, "the readback reminder came back after the readback cancelled it")

	// A newer outcome sets it again, as a controller may.
	again := set
	again.Version = 6
	require.NoError(t, store.Schedule(t.Context(), again))
	due, err = store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	assert.Len(t, due, 1)
}

// A timer fires, and before the firing console clears it the controller moves
// it to a new deadline. Clearing the fired one must leave the new one.
func TestClearingAFiredTimerLeavesItsNewDeadline(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	fired := timer("flight-a", "tx:readback", now.Add(-time.Second))
	require.NoError(t, store.Schedule(t.Context(), fired))
	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, due, 1)

	moved := timer("flight-a", "tx:readback", now.Add(30*time.Second))
	require.NoError(t, store.Schedule(t.Context(), moved))
	require.NoError(t, store.Clear(t.Context(), due[0]))

	due, err = store.Due(t.Context(), now.Add(time.Minute), 32)
	require.NoError(t, err)
	require.Len(t, due, 1, "the reminder the controller set again was cleared with the one that fired")
	assert.Equal(t, moved.Deadline, due[0].Deadline)
}

// A deadline is the position's that set it, and fires there whichever
// console reads it back.
func TestATimerComesBackNamingThePositionThatSetIt(t *testing.T) {
	store := controllerTimerStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	set := timer("flight-a", "tx:readback", now.Add(-time.Second))
	set.Role = contract.RoleCenter
	set.Station, set.Facility = "ZWWW_CTR", "ZWWW"
	require.NoError(t, store.Schedule(t.Context(), set))

	due, err := store.Due(t.Context(), now, 32)
	require.NoError(t, err)
	require.Len(t, due, 1)
	assert.Equal(t, "ZWWW_CTR", due[0].Station)
	assert.Equal(t, "ZWWW", due[0].Facility)
}
