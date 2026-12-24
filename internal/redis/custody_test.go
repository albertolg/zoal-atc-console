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

func custodyStore(t *testing.T) *redisstore.CustodyStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewCustodyStore(client)
}

func TestInterestIsEveryControllerThatHasWorkedTheFlight(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleTower, "CYOW", ""))
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", ""))
	require.NoError(t, store.Note(t.Context(), "flight-b", contract.RoleCenter, "CZUL", ""))

	roles, err := store.Roles(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, []contract.Role{contract.RoleGround, contract.RoleTower}, roles,
		"in control-chain order, and each role once")

	none, err := store.Roles(t.Context(), "flight-nobody-worked")
	require.NoError(t, err)
	assert.Empty(t, none)
}

// The facility travels with the interest, because it is what lets a role keep
// hearing about an aircraft that has flown off its own field's plate.
func TestInterestRemembersWhereEachRoleWasWorkingFrom(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleDeparture, "CYOW", ""))

	facility, known, err := store.Facility(t.Context(), "flight-a", contract.RoleDeparture)
	require.NoError(t, err)
	assert.True(t, known)
	assert.Equal(t, "CYOW", facility)

	// A role that acted with no station behind it has not moved anywhere.
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleDeparture, "", ""))
	facility, known, err = store.Facility(t.Context(), "flight-a", contract.RoleDeparture)
	require.NoError(t, err)
	assert.True(t, known)
	assert.Equal(t, "CYOW", facility, "an empty facility does not erase the last known one")

	_, known, err = store.Facility(t.Context(), "flight-a", contract.RoleTower)
	require.NoError(t, err)
	assert.False(t, known, "a role that never worked this flight was never anywhere")

	_, known, err = store.Facility(t.Context(), "flight-nobody-worked", contract.RoleDeparture)
	require.NoError(t, err)
	assert.False(t, known)
}

// The role a flight was last handed to is what routing reads, and a later
// handoff replaces it.
func TestTheLastHandoffIsTheOneRemembered(t *testing.T) {
	store := custodyStore(t)
	_, handed, err := store.HandedTo(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, handed)

	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleDeparture, "", 0, time.Time{}))
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleApproach, "", 0, time.Time{}))
	role, handed, err := store.HandedTo(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.True(t, handed)
	assert.Equal(t, contract.RoleApproach, role)
}

// The position a handoff named is remembered with it, and a later handoff that
// names none forgets it: the pilot is not on their way there any more.
func TestTheHandedPositionFollowsTheLastHandoff(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleCenter, "KZNY_CTR", 118950000, time.Time{}))
	station, channel, err := store.HandedContact(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, "KZNY_CTR", station)
	assert.Equal(t, contract.FrequencyHz(118950000), channel)

	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleTower, "", 0, time.Time{}))
	station, channel, err = store.HandedContact(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Empty(t, station)
	assert.Zero(t, channel)
}

// The channel the handoff named is kept beside it, replaced by the next, and
// forgotten with the flight.
func TestTheHandedChannelFollowsTheLastHandoff(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleCenter, "ZUL_CN", 118950000, time.Time{}))
	channel, known, err := store.HandedChannel(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.True(t, known)
	assert.Equal(t, contract.FrequencyHz(118950000), channel)

	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleApproach, "CYOW_OA", 0, time.Time{}))
	_, known, err = store.HandedChannel(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, known)

	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleCenter, "ZYZ_PI", 132450000, time.Time{}))
	require.NoError(t, store.Forget(t.Context(), "flight-a"))
	_, known, err = store.HandedChannel(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, known)
}

// Who has the aircraft, role by role: the position each worked it from, read
// back in the order of the control chain, and dropped when the session ends.
func TestCustodyIsRecordedPerRoleAndForgotten(t *testing.T) {
	store := custodyStore(t)

	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleApproach, "RKSI", "RKSI_APP_2"))
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleCenter, "RKRR", "RKRR_CTR"))
	require.NoError(t, store.Note(t.Context(), "flight-a", contract.RoleCenter, "", ""), "nothing to say leaves it alone")
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleApproach, "RKSI_APP_2", 119750000, time.Time{}))

	station, held, err := store.Station(t.Context(), "flight-a", contract.RoleCenter)
	require.NoError(t, err)
	require.True(t, held)
	assert.Equal(t, "RKRR_CTR", station)

	worked, err := store.WorkedStations(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, []string{"RKSI_APP_2", "RKRR_CTR"}, worked, "the control chain's order")

	require.NoError(t, store.Forget(t.Context(), "flight-a"))
	worked, err = store.WorkedStations(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Empty(t, worked)
	_, handed, err := store.HandedStation(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, handed)
}

// A readback is waited for by the role that asked for it, until that role has
// taken one; another role's answer does not end the wait, and a new flight
// forgets it.
func TestAWaitForAReadbackBelongsToTheRoleThatAskedForIt(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Awaiting(t.Context(), "flight-a", contract.RoleGround, 118100000))

	role, on, waiting, err := store.AwaitingReply(t.Context(), "flight-a")
	require.NoError(t, err)
	require.True(t, waiting)
	assert.Equal(t, contract.RoleGround, role)
	assert.Equal(t, contract.FrequencyHz(118100000), on)

	require.NoError(t, store.Answered(t.Context(), "flight-a", contract.RoleTower))
	_, _, waiting, err = store.AwaitingReply(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.True(t, waiting, "Tower answering is not Ground's readback")

	require.NoError(t, store.Answered(t.Context(), "flight-a", contract.RoleGround))
	_, _, waiting, err = store.AwaitingReply(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, waiting)

	require.NoError(t, store.Awaiting(t.Context(), "flight-a", contract.RoleGround, 118100000))
	require.NoError(t, store.Forget(t.Context(), "flight-a"))
	_, _, waiting, err = store.AwaitingReply(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, waiting)
}

// Outcomes are read through one consumer group per role, so a flight's
// handoffs from two roles can be applied in either order. The pilot is on
// their way to the position named by the handoff decided last.
func TestAnOlderHandoffReadLateDoesNotReplaceTheNewerOne(t *testing.T) {
	store := custodyStore(t)
	decided := time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleCenter, "CZUL_CTR", 132450000, decided))
	// Tower's handoff to Departure, decided four minutes earlier, read now.
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleDeparture, "CYUL_DEP", 124650000, decided.Add(-4*time.Minute)))

	station, channel, err := store.HandedContact(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.Equal(t, "CZUL_CTR", station)
	assert.Equal(t, contract.FrequencyHz(132450000), channel)
	role, found, err := store.HandedTo(t.Context(), "flight-a")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleCenter, role)

	// After "new flight", a late handoff from before it is still refused.
	require.NoError(t, store.Forget(t.Context(), "flight-a"))
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleDeparture, "CYUL_DEP", 124650000, decided.Add(-time.Minute)))
	_, found, err = store.HandedTo(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, found)
}

// Consoles of two builds share these records during a rollout, so the Go
// stores may be renamed and divided and the keys under them may not.
func TestControllerTimersAndCustodyKeepTheirKeys(t *testing.T) {
	prefix := redistest.Prefix(t)
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	custody := redisstore.NewCustodyStore(client)
	timers := redisstore.NewControllerTimerStore(client)

	set := timer("flight-a", "tx:readback", time.Now().Add(time.Minute))
	set.Version = 1
	require.NoError(t, timers.Schedule(t.Context(), set))
	require.NoError(t, custody.Note(t.Context(), "flight-a", contract.RoleGround, "CYOW", "CYOW_GND"))
	require.NoError(t, custody.Handed(t.Context(), "flight-a", contract.RoleTower, "CYOW_TWR", 118800000, time.Now()))
	require.NoError(t, custody.Awaiting(t.Context(), "flight-a", contract.RoleGround, 121900000))

	written, err := client.Raw().Keys(t.Context(), client.Key("*")).Result()
	require.NoError(t, err)
	var want []string
	for _, parts := range [][]string{
		{"controller-timers"},
		{"controller-timer-kinds"},
		{"controller-timer-fence", "ground", "flight-a"},
		{"controller-interest", "flight-a"},
		{"controller-facility", "flight-a"},
		{"controller-station", "flight-a"},
		{"controller-handed", "flight-a"},
		{"controller-handed-at", "flight-a"},
		{"controller-handed-station", "flight-a"},
		{"controller-handed-channel", "flight-a"},
		{"controller-awaiting-readback", "flight-a"},
	} {
		want = append(want, client.Key(parts...))
	}
	assert.ElementsMatch(t, want, written)
}

// Routing sends the pilot's next call to the position they were told to
// contact, when the handoff named one.
func TestTheHandedStationIsTheOneTheLastHandoffNamed(t *testing.T) {
	store := custodyStore(t)
	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleCenter, " CZUL_CTR ", 0, time.Time{}))
	station, handed, err := store.HandedStation(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.True(t, handed)
	assert.Equal(t, "CZUL_CTR", station)

	require.NoError(t, store.Handed(t.Context(), "flight-a", contract.RoleTower, "", 0, time.Time{}))
	_, handed, err = store.HandedStation(t.Context(), "flight-a")
	require.NoError(t, err)
	assert.False(t, handed)
}

// A record names a flight and a controller there is. Anything else is refused
// and leaves nothing behind.
func TestCustodyOfNobodyIsRefused(t *testing.T) {
	store := custodyStore(t)
	ctx := t.Context()
	const nobody = contract.Role("apron")
	require.Error(t, store.Note(ctx, " ", contract.RoleTower, "CYOW", ""))
	require.Error(t, store.Note(ctx, "flight-a", nobody, "CYOW", ""))
	require.Error(t, store.Handed(ctx, "", contract.RoleTower, "", 0, time.Time{}))
	require.Error(t, store.Handed(ctx, "flight-a", nobody, "", 0, time.Time{}))
	require.Error(t, store.Awaiting(ctx, "flight-a", nobody, 118_100_000))
	_, _, err := store.Facility(ctx, "", contract.RoleTower)
	require.Error(t, err)
	_, _, err = store.Facility(ctx, "flight-a", nobody)
	require.Error(t, err)

	// An instruction said on no channel is not one a call can answer.
	require.NoError(t, store.Awaiting(ctx, "flight-a", contract.RoleTower, 0))

	roles, err := store.Roles(ctx, "flight-a")
	require.NoError(t, err)
	assert.Empty(t, roles)
	_, handed, err := store.HandedTo(ctx, "flight-a")
	require.NoError(t, err)
	assert.False(t, handed)
	_, _, waiting, err := store.AwaitingReply(ctx, "flight-a")
	require.NoError(t, err)
	assert.False(t, waiting)
}

// During a rollout another build may have written a role or a shape this one
// does not know. That is nobody, not an error that stops a turn being routed.
func TestCustodyThisBuildCannotReadIsNobody(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewCustodyStore(client)
	ctx := t.Context()
	set := func(family, value string) {
		require.NoError(t, client.Raw().Set(ctx, client.Key(family, "flight-a"), value, time.Minute).Err())
	}
	require.NoError(t, client.Raw().SAdd(ctx, client.Key("controller-interest", "flight-a"), "apron", "tower").Err())
	roles, err := store.Roles(ctx, "flight-a")
	require.NoError(t, err)
	assert.Equal(t, []contract.Role{contract.RoleTower}, roles)

	set("controller-handed", "apron")
	_, handed, err := store.HandedTo(ctx, "flight-a")
	require.NoError(t, err)
	assert.False(t, handed)

	for _, value := range []string{"tower", "tower|", "tower|soon", "tower|0", "apron|118100000"} {
		set("controller-awaiting-readback", value)
		_, _, waiting, err := store.AwaitingReply(ctx, "flight-a")
		require.NoError(t, err)
		assert.False(t, waiting, "%q", value)
	}
}

// A turn from no known flight has no history, and asking is not a failure.
func TestNoFlightHasNoCustody(t *testing.T) {
	store := custodyStore(t)
	ctx := t.Context()
	_, held, err := store.Station(ctx, " ", contract.RoleTower)
	require.NoError(t, err)
	assert.False(t, held)
	worked, err := store.WorkedStations(ctx, " ")
	require.NoError(t, err)
	assert.Empty(t, worked)
	station, channel, err := store.HandedContact(ctx, " ")
	require.NoError(t, err)
	assert.Empty(t, station)
	assert.Zero(t, channel)
	_, handed, err := store.HandedTo(ctx, " ")
	require.NoError(t, err)
	assert.False(t, handed)
	_, _, waiting, err := store.AwaitingReply(ctx, " ")
	require.NoError(t, err)
	assert.False(t, waiting)
	require.NoError(t, store.Forget(ctx, " "))
}

// Not knowing who has an aircraft is different from nobody having it: a turn
// is retried on the first and routed afresh on the second.
func TestCustodyWithNoRedisIsAnErrorAndNotNobody(t *testing.T) {
	client, _ := redisClients(t)
	store := redisstore.NewCustodyStore(client)
	require.NoError(t, client.Close())
	ctx := t.Context()
	for name, ask := range map[string]func() error{
		"note":     func() error { return store.Note(ctx, "flight-a", contract.RoleTower, "CYOW", "CYOW_TWR") },
		"roles":    func() error { _, err := store.Roles(ctx, "flight-a"); return err },
		"facility": func() error { _, _, err := store.Facility(ctx, "flight-a", contract.RoleTower); return err },
		"station":  func() error { _, _, err := store.Station(ctx, "flight-a", contract.RoleTower); return err },
		"worked":   func() error { _, err := store.WorkedStations(ctx, "flight-a"); return err },
		"forget":   func() error { return store.Forget(ctx, "flight-a") },
		"handed": func() error {
			return store.Handed(ctx, "flight-a", contract.RoleTower, "CYOW_TWR", 118_800_000, time.Now())
		},
		"handed contact": func() error { _, _, err := store.HandedContact(ctx, "flight-a"); return err },
		"handed station": func() error { _, _, err := store.HandedStation(ctx, "flight-a"); return err },
		"handed channel": func() error { _, _, err := store.HandedChannel(ctx, "flight-a"); return err },
		"handed to":      func() error { _, _, err := store.HandedTo(ctx, "flight-a"); return err },
		"awaiting":       func() error { return store.Awaiting(ctx, "flight-a", contract.RoleTower, 118_800_000) },
		"answered":       func() error { return store.Answered(ctx, "flight-a", contract.RoleTower) },
	} {
		assert.ErrorContains(t, ask(), "flight-a", name)
	}
}
