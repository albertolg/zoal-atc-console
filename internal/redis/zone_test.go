package redis_test

import (
	"context"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func zoneStore(t *testing.T) *redisstore.ZoneStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewZoneStore(client)
}

// route is one aircraft's planned taxi, as the zones that lock it.
func route(flight string, until time.Time, path ...string) []contract.SurfaceZone {
	return contract.ZonesAlong("CYOW", flight, "taxi", until, path)
}

func placesOf(zones []contract.SurfaceZone) []string {
	places := make([]string, 0, len(zones))
	for _, zone := range zones {
		places = append(places, zone.Place)
	}
	return places
}

// Aircraft following each other down one taxiway is normal operations and must
// not be refused.
func TestAircraftFollowingEachOtherBothHoldTheSameTaxiway(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	first, err := store.Reserve(t.Context(), route("first", until, "A1", "A2", "A3"))
	require.NoError(t, err)
	assert.True(t, first.Granted)

	second, err := store.Reserve(t.Context(), route("second", until, "A1", "A2", "A3"))
	require.NoError(t, err)
	assert.True(t, second.Granted, "the same way down one taxiway is a queue, not a conflict")

	held, err := store.Held(t.Context(), "CYOW", "second")
	require.NoError(t, err)
	assert.Len(t, held, 3, "two segments and the point between them")
}

// Two consoles routing two aircraft at each other down one taxiway must not
// both succeed.
func TestTwoAircraftAreNeverSentDownOneTaxiwayAtEachOther(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	outbound, err := store.Reserve(t.Context(), route("outbound", until, "A1", "A2"))
	require.NoError(t, err)
	require.True(t, outbound.Granted)

	inbound, err := store.Reserve(t.Context(), route("inbound", until, "A2", "A1"))
	require.NoError(t, err)
	assert.False(t, inbound.Granted)

	// The refusal names what holds the taxiway, so the controller can tell the
	// pilot.
	require.Len(t, inbound.Conflicts, 1)
	assert.Equal(t, "outbound", inbound.Conflicts[0].FlightID)
	assert.Equal(t, "taxi", inbound.Conflicts[0].Purpose)
}

// Two taxiways that cross share no segment, only the intersection, so that is
// what must be refused.
func TestTwoAircraftAreNeverSentThroughOneIntersectionAtOnce(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	eastbound, err := store.Reserve(t.Context(), route("eastbound", until, "WEST", "X", "EAST"))
	require.NoError(t, err)
	require.True(t, eastbound.Granted)

	northbound, err := store.Reserve(t.Context(), route("northbound", until, "SOUTH", "X", "NORTH"))
	require.NoError(t, err)
	assert.False(t, northbound.Granted, "their paths cross at X and share nothing else")
	require.Len(t, northbound.Conflicts, 1)
	assert.Equal(t, "intersection:X", northbound.Conflicts[0].Place)
}

// Two aircraft joining one taxiway from different ones are a queue with an
// order. The one that took the join first is reported to the second, and only
// on the reservation that first takes it.
func TestAircraftMergingOntoOneTaxiwayBothHoldTheJoin(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	first, err := store.Reserve(t.Context(), route("first", until, "WEST", "X", "EAST", "E2"))
	require.NoError(t, err)
	require.True(t, first.Granted)
	assert.Empty(t, first.Merging)

	second, err := store.Reserve(t.Context(), route("second", until, "NORTH", "X", "EAST", "E2"))
	require.NoError(t, err)
	assert.True(t, second.Granted, "joining from another taxiway is a merge, not a conflict")
	require.Len(t, second.Merging, 1)
	assert.Equal(t, "first", second.Merging[0].FlightID)
	assert.Equal(t, "intersection:X", second.Merging[0].Place)

	again, err := store.Reserve(t.Context(), route("first", until, "WEST", "X", "EAST", "E2"))
	require.NoError(t, err)
	assert.True(t, again.Granted)
	assert.Empty(t, again.Merging, "the first to take the join still goes first")

	againSecond, err := store.Reserve(t.Context(), route("second", until, "NORTH", "X", "EAST", "E2"))
	require.NoError(t, err)
	assert.Empty(t, againSecond.Merging, "an order is given once, when the join is taken")
}

// An aircraft following another that turns off ahead of it is behind it the
// whole way, and is not refused for the turn the other makes.
func TestAircraftDivergingAtAnIntersectionBothHoldIt(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	first, err := store.Reserve(t.Context(), route("first", until, "WEST", "X", "NORTH"))
	require.NoError(t, err)
	require.True(t, first.Granted)

	second, err := store.Reserve(t.Context(), route("second", until, "WEST", "X", "EAST"))
	require.NoError(t, err)
	assert.True(t, second.Granted, "arriving the same way and leaving by another exit is a queue that splits")
	assert.Empty(t, second.Merging, "and it needs no order: the one ahead is already ahead")
}

// A merge onto the exit somebody else is arriving by is a head-on inside the
// intersection, and a path across the other's is a crossing.
func TestAJoinThatIsNotAMergeIsStillRefused(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	first, err := store.Reserve(t.Context(), route("first", until, "WEST", "X", "EAST"))
	require.NoError(t, err)
	require.True(t, first.Granted)

	for name, path := range map[string][]string{
		"head-on":  {"NORTH", "X", "WEST"},
		"crossing": {"NORTH", "X", "SOUTH"},
	} {
		refused, err := store.Reserve(t.Context(), route(name, until, path...))
		require.NoError(t, err)
		assert.False(t, refused.Granted, name)
	}
}

// A route taken halfway would block others for an instruction that was never
// issued, and nothing would give the pavement back.
func TestARefusedRouteTakesNoneOfItsPavement(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	blocker, err := store.Reserve(t.Context(), route("blocker", until, "C2", "C1"))
	require.NoError(t, err)
	require.True(t, blocker.Granted)

	// Three clear segments and one that is not.
	long, err := store.Reserve(t.Context(), route("long", until, "A1", "B1", "C1", "C2", "D1"))
	require.NoError(t, err)
	require.False(t, long.Granted)

	held, err := store.Held(t.Context(), "CYOW", "long")
	require.NoError(t, err)
	assert.Empty(t, held, "none of it, not the part that was free")

	// The pavement it did not take is still free for somebody else.
	other, err := store.Reserve(t.Context(), route("other", until, "A1", "B1"))
	require.NoError(t, err)
	assert.True(t, other.Granted)
}

// A reissued instruction and a reclaimed controller turn both re-take pavement
// the same aircraft already holds, and must not be refused by it.
func TestAFlightRetakingItsOwnPavementExtendsItRatherThanLosingIt(t *testing.T) {
	store := zoneStore(t)

	first := time.Now().Add(30 * time.Second)
	taken, err := store.Reserve(t.Context(), route("flight", first, "A1", "A2"))
	require.NoError(t, err)
	require.True(t, taken.Granted)

	later := time.Now().Add(5 * time.Minute)
	again, err := store.Reserve(t.Context(), route("flight", later, "A1", "A2"))
	require.NoError(t, err)
	assert.True(t, again.Granted, "an aircraft is never refused by itself")

	held, err := store.Held(t.Context(), "CYOW", "flight")
	require.NoError(t, err)
	require.Len(t, held, 1)
	assert.WithinDuration(t, later, held[0].Until, time.Second, "the later expiry stands")
}

// Release follows the aircraft: what it is past is given back and what it is
// still on is not.
func TestPavementIsGivenBackAPieceAtATime(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	zones := route("moving", until, "A1", "A2", "A3")
	taken, err := store.Reserve(t.Context(), zones)
	require.NoError(t, err)
	require.True(t, taken.Granted)

	behind := contract.Segment("CYOW", "moving", "A1", "A2")
	require.NoError(t, store.Release(t.Context(), "CYOW", "moving", behind.Place))

	held, err := store.Held(t.Context(), "CYOW", "moving")
	require.NoError(t, err)
	assert.NotContains(t, placesOf(held), behind.Place, "the segment it is past is somebody else's")
	assert.Contains(t, placesOf(held), contract.Segment("CYOW", "moving", "A2", "A3").Place,
		"and the one it is on is not")

	// An oncoming aircraft can now have the piece that was given back, and
	// still not the piece that was not.
	oncoming, err := store.Reserve(t.Context(), route("oncoming", until, "A2", "A1"))
	require.NoError(t, err)
	assert.True(t, oncoming.Granted)

	further, err := store.Reserve(t.Context(), route("further", until, "A3", "A2"))
	require.NoError(t, err)
	assert.False(t, further.Granted)
}

// A cancelled taxi, a failed delivery and an ended flight session all need the
// whole route back without reconstructing what it was.
func TestReleasingNothingInParticularReleasesEverythingTheFlightHolds(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	taken, err := store.Reserve(t.Context(), route("cancelled", until, "A1", "A2", "A3", "A4"))
	require.NoError(t, err)
	require.True(t, taken.Granted)

	require.NoError(t, store.Release(t.Context(), "CYOW", "cancelled"))

	held, err := store.Held(t.Context(), "CYOW", "cancelled")
	require.NoError(t, err)
	assert.Empty(t, held)

	// Every piece of it is free again, including the intersections.
	reversed, err := store.Reserve(t.Context(), route("reversed", until, "A4", "A3", "A2", "A1"))
	require.NoError(t, err)
	assert.True(t, reversed.Granted)
}

// A late release from a withdrawn instruction must not free pavement the
// aircraft that now holds it is taxiing on.
func TestOnlyTheFlightHoldingAPlaceCanGiveItBack(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(2 * time.Minute)

	holder, err := store.Reserve(t.Context(), route("holder", until, "A1", "A2"))
	require.NoError(t, err)
	require.True(t, holder.Granted)

	place := contract.Segment("CYOW", "holder", "A1", "A2").Place
	require.NoError(t, store.Release(t.Context(), "CYOW", "stranger", place))

	held, err := store.Held(t.Context(), "CYOW", "holder")
	require.NoError(t, err)
	assert.Len(t, held, 1, "a stranger's release frees nothing")

	oncoming, err := store.Reserve(t.Context(), route("oncoming", until, "A2", "A1"))
	require.NoError(t, err)
	assert.False(t, oncoming.Granted)
}

// The expiry is crash recovery: a console killed holding a taxiway must not
// keep it.
func TestAConsoleThatDiesHoldingPavementDoesNotKeepIt(t *testing.T) {
	store := zoneStore(t)

	dying, err := store.Reserve(t.Context(), route("dying", time.Now().Add(150*time.Millisecond), "A1", "A2"))
	require.NoError(t, err)
	require.True(t, dying.Granted)

	blocked, err := store.Reserve(t.Context(), route("blocked", time.Now().Add(time.Minute), "A2", "A1"))
	require.NoError(t, err)
	require.False(t, blocked.Granted, "while it stands, it stands")

	require.Eventually(t, func() bool {
		reservation, err := store.Reserve(t.Context(), route("blocked", time.Now().Add(time.Minute), "A2", "A1"))
		return err == nil && reservation.Granted
	}, 3*time.Second, 50*time.Millisecond, "the abandoned zone lapses")

	held, err := store.Held(t.Context(), "CYOW", "dying")
	require.NoError(t, err)
	assert.Empty(t, held, "and a lapsed zone is not still held")
}

func TestOneReservationCoversOneFlightAtOneField(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(time.Minute)

	mixed := append(route("one", until, "A1", "A2"), route("two", until, "B1", "B2")...)
	_, err := store.Reserve(t.Context(), mixed)
	assert.ErrorContains(t, err, "one flight at one facility",
		"a refusal for one aeroplane must not cancel another's route")
}

func TestAnEmptyRouteIsGranted(t *testing.T) {
	store := zoneStore(t)

	reservation, err := store.Reserve(t.Context(), nil)
	require.NoError(t, err)
	assert.True(t, reservation.Granted, "an aircraft already where it is going asks for no pavement")
}

// A route is refused whole when any part of it cannot be taken as asked, and
// what the index still lists after a place lapsed is not held.
func TestARouteIsRefusedBeforeAnyOfItIsTaken(t *testing.T) {
	store := zoneStore(t)
	until := time.Now().Add(time.Minute)
	nameless := route("flight-1", until, "A1", "A2", "A3")
	nameless[1].Place = ""
	lapsed := route("flight-1", until, "A1", "A2", "A3")
	lapsed[1].Until = time.Now().Add(-time.Second)
	for name, zones := range map[string][]contract.SurfaceZone{"a place with no name": nameless, "a place already lapsed": lapsed} {
		granted, err := store.Reserve(t.Context(), zones)
		require.Error(t, err, name)
		assert.False(t, granted.Granted, name)
	}
	held, err := store.Held(t.Context(), "CYOW", "flight-1")
	require.NoError(t, err)
	assert.Empty(t, held)
	require.NoError(t, store.Release(t.Context(), "CYOW", "flight-1"), "holding nothing, there is nothing to give back")
}

func TestPavementGoneFromUnderItsIndexIsNotHeld(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewZoneStore(client)
	taxi := route("flight-1", time.Now().Add(time.Minute), "A1", "A2", "A3")
	granted, err := store.Reserve(t.Context(), taxi)
	require.NoError(t, err)
	require.True(t, granted.Granted)
	require.NoError(t, client.Raw().Del(t.Context(), client.Key("surface-zone", "CYOW:"+taxi[0].Place)).Err())

	held, err := store.Held(t.Context(), "CYOW", "flight-1")
	require.NoError(t, err)
	assert.ElementsMatch(t, placesOf(taxi[1:]), placesOf(held))
}

// roundTrips counts how often a client goes to Redis to read, a pipeline as one.
// Setting up a connection is not counted: when the pool does it is chance.
type roundTrips struct{ made int }

func (*roundTrips) DialHook(next redisgo.DialHook) redisgo.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) { return next(ctx, network, addr) }
}

func (r *roundTrips) ProcessHook(next redisgo.ProcessHook) redisgo.ProcessHook {
	return func(ctx context.Context, cmd redisgo.Cmder) error {
		if reads(cmd) {
			r.made++
		}
		return next(ctx, cmd)
	}
}

func (r *roundTrips) ProcessPipelineHook(next redisgo.ProcessPipelineHook) redisgo.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redisgo.Cmder) error {
		if slices.ContainsFunc(cmds, reads) {
			r.made++
		}
		return next(ctx, cmds)
	}
}

func reads(cmd redisgo.Cmder) bool { return cmd.Name() == "smembers" || cmd.Name() == "hget" }

// Ground asks what every aircraft near a taxiing one holds, on every report. At
// one round trip a place it fell a minute behind at a full Denver (#1801).
func TestALongTaxiIsReadInAsManyRoundTripsAsAShortOne(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewZoneStore(client)
	until := time.Now().Add(time.Minute)
	trips := map[string]int{}
	for flight, length := range map[string]int{"short": 3, "long": 60} {
		var path []string
		for i := range length {
			path = append(path, fmt.Sprintf("%s%d", flight, i))
		}
		taxi := route(flight, until, path...)
		granted, err := store.Reserve(t.Context(), taxi)
		require.NoError(t, err)
		require.True(t, granted.Granted)

		counted := &roundTrips{}
		client.Raw().AddHook(counted)
		held, err := store.Held(t.Context(), "CYOW", flight)
		require.NoError(t, err)
		assert.ElementsMatch(t, placesOf(taxi), placesOf(held))
		trips[flight] = counted.made
	}
	assert.Equal(t, trips["short"], trips["long"])
}

// A place that lapsed is not held, and a read that failed behind it is still an
// error: Ground must never take part of a taxi for the whole of it.
func TestAFailedReadBehindALapsedPlaceIsAnError(t *testing.T) {
	client := isolatedClient(t)
	store := redisstore.NewZoneStore(client)
	taxi := route("flight-1", time.Now().Add(time.Minute), "A1", "A2", "A3")
	granted, err := store.Reserve(t.Context(), taxi)
	require.NoError(t, err)
	require.True(t, granted.Granted)
	for index, zone := range taxi {
		key := client.Key("surface-zone", "CYOW:"+zone.Place)
		require.NoError(t, client.Raw().Del(t.Context(), key).Err())
		if index == len(taxi)-1 {
			require.NoError(t, client.Raw().Set(t.Context(), key, "not a hash", time.Minute).Err())
		}
	}

	_, err = store.Held(t.Context(), "CYOW", "flight-1")
	require.Error(t, err)
}
