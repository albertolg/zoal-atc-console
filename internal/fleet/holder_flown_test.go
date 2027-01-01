package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// flownLeases is a console's leases with a Redis that can stop answering.
type flownLeases struct {
	*redisstore.OwnershipStore
	away bool
}

func (l *flownLeases) Claim(ctx context.Context, flightID string) (gateway.Lease, error) {
	if l.away {
		return gateway.Lease{}, errors.New("redis is away")
	}
	return l.OwnershipStore.Claim(ctx, flightID)
}

func (l *flownLeases) Renew(ctx context.Context, leases ...gateway.Lease) ([]gateway.Lease, error) {
	if l.away {
		return nil, errors.New("redis is away")
	}
	return l.OwnershipStore.Renew(ctx, leases...)
}

// flownStore is the aircraft kept under prefix, over a connection of its own
// that a test may close.
func flownStore(t *testing.T, prefix string) (*redisstore.AIAircraftStore, *redisstore.Client) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store, err := redisstore.NewAIAircraftStore(client, keptFor)
	require.NoError(t, err)
	return store, client
}

// newFlownConsole is newConsole whose fleet lease lasts a minute, so nothing
// but the test takes it away however slowly the test runs.
func newFlownConsole(t *testing.T, prefix, name string) (aConsole, *flownLeases) {
	t.Helper()
	c := newConsole(t, prefix, name)
	_, client := flownStore(t, prefix)
	own, err := redisstore.NewOwnershipStore(client, name, time.Minute)
	require.NoError(t, err)
	leases := &flownLeases{OwnershipStore: own}
	c.holder.leases = leases
	t.Cleanup(func() {
		for _, id := range c.cockpit.Aboard() {
			_ = c.cockpit.Drop(context.Background(), id, aipilot.ReasonConsoleStopping)
		}
	})
	return c, leases
}

// flownBoard puts another aircraft on a console, parked at WEST.
func (c *aConsole) flownBoard(t *testing.T, aircraft aipilot.Aircraft) {
	t.Helper()
	c.fleet.add(aircraft.FlightID, flownParked(worldWest), "WEST", "EAST", nil,
		wire.TelemetrySnapshot{COM1FreqMHz: 121.9, ActiveCOM: 1})
	require.NoError(t, c.cockpit.Board(t.Context(), aircraft, c.fleet.position(aircraft.FlightID)))
	c.holder.boarded(aircraft)
}

// The holder run as the console runs it takes the fleet, and gives it back
// saved when the console stops: another takes it at once rather than waiting
// for a lease to lapse, and flies its aircraft on.
func TestARunningHolderHandsTheFleetOverWhenItsConsoleStops(t *testing.T) {
	t.Parallel()
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	b, _ := newFlownConsole(t, prefix, "console-b")
	a.board(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	stopped := make(chan error, 1)
	go func() { stopped <- a.holder.run(ctx) }()
	require.Eventually(t, a.holder.Holding, 10*simulateEvery, 20*time.Millisecond)
	b.holder.tick(t.Context())
	require.False(t, b.holder.Holding())

	stop()
	require.NoError(t, <-stopped)
	assert.False(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	b.holder.tick(t.Context())
	require.True(t, b.holder.Holding())
	assert.Equal(t, []string{taxiing.FlightID}, b.cockpit.Aboard())
	noSessionEnded(t, b.streams)
}

// A lease Redis did not answer about is neither won nor lost: a console
// without the fleet does not take it, and the one flying it flies on until it
// hears otherwise.
func TestAFleetLeaseRedisDidNotAnswerAboutChangesNothing(t *testing.T) {
	a, leases := newFlownConsole(t, redistest.Prefix(t), "console-a")
	leases.away = true
	a.holder.tick(t.Context())
	require.False(t, a.holder.Holding())

	leases.away = false
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	a.board(t)
	leases.away = true
	a.holder.renewed = time.Time{}
	a.holder.tick(t.Context())
	assert.True(t, a.holder.Holding())
	assert.Equal(t, []string{taxiing.FlightID}, a.cockpit.Aboard())
	assert.True(t, a.holder.renewed.IsZero(), "due again on the next tick, not a third of a lease later")
}

// lapse is a lease running out with nobody to take it.
func (l *flownLeases) lapse(t *testing.T, flightID string) {
	t.Helper()
	console, epoch, held := l.Holder(t.Context(), flightID)
	require.True(t, held)
	require.NoError(t, l.Release(t.Context(), gateway.Lease{FlightID: flightID, Epoch: epoch, Console: console}))
}

// A console too slow to renew its leases is too slow to save as well: at
// O'Hare on 25 December each aircraft was flown on from a save 36 seconds old,
// had forgotten what it was told since, and jumped back. Whichever lease
// lapsed, the aircraft is flown on as it was when it was let go.
func TestALapsedLeaseLosesNothingThePilotWasTold(t *testing.T) {
	for _, lapsed := range []string{"the fleet's", "the aircraft's", "both"} {
		t.Run(lapsed, func(t *testing.T) {
			a, leases := newFlownConsole(t, redistest.Prefix(t), "console-a")
			a.holder.tick(t.Context())
			a.flownBoard(t, taxiing)
			a.holder.saved = time.Time{}
			a.holder.tick(t.Context())

			// Everything from here on is later than the last save.
			a.holder.saved = time.Now().Add(time.Hour)
			require.True(t, a.cockpit.Tune(taxiing.FlightID, 118_800_000))
			require.True(t, a.cockpit.Squawk(taxiing.FlightID, "4776"))
			cleared := []contract.Element{contract.Actionless(contract.ElementHoldPosition)}
			a.pilots.Heard(aipilot.Heard{FlightID: taxiing.FlightID, Generation: 3, At: time.Now(), Elements: cleared})
			fly(a, 300*time.Millisecond)
			was, _ := a.fleet.state(taxiing.FlightID)
			if lapsed != "the fleet's" {
				leases.lapse(t, taxiing.FlightID)
			}
			if lapsed == "the aircraft's" {
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				go func() { _ = a.cockpit.Run(ctx) }()
				require.Eventually(t, func() bool { return len(a.cockpit.Aboard()) == 0 }, 5*time.Second, 10*time.Millisecond)
			} else {
				leases.lapse(t, fleetLeaseID)
				a.holder.renewed = time.Time{}
				a.holder.tick(t.Context())
				require.False(t, a.holder.Holding())
			}

			a.holder.tick(t.Context())
			require.Equal(t, []string{taxiing.FlightID}, a.cockpit.Aboard())
			radio, _ := a.cockpit.Radio(taxiing.FlightID)
			assert.Equal(t, aipilot.Radio{Tuned: 118_800_000, Squawk: 4776}, radio)
			mind, _ := a.pilots.Snapshot(taxiing.FlightID)
			assert.Equal(t, cleared, mind.Owed, "still to do what it was told")
			state, _ := a.fleet.state(taxiing.FlightID)
			assert.False(t, state.Simulated.Before(was.Simulated), "flown on from where it was, not from its last save")
			noSessionEnded(t, a.streams)
		})
	}
}

// An aircraft another console flew while this one had lost its lease is that
// console's, even after it let the aircraft go again: what this one remembers
// is the older state, and is not saved over it.
func TestAnAircraftFlownElsewhereMeanwhileIsNotSavedBack(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, leases := newFlownConsole(t, prefix, "console-a")
	_, other := newFlownConsole(t, prefix, "console-b")
	a.holder.tick(t.Context())
	a.flownBoard(t, taxiing)
	leases.lapse(t, taxiing.FlightID)
	_, err := other.Claim(t.Context(), taxiing.FlightID)
	require.NoError(t, err)
	other.lapse(t, taxiing.FlightID)

	a.holder.handOver(t.Context(), "fleet_lost")
	still, err := a.holder.store.Kept(t.Context(), taxiing.FlightID)
	require.NoError(t, err)
	assert.False(t, still)
	_, _, held := leases.Holder(t.Context(), taxiing.FlightID)
	assert.False(t, held, "and its lease is left free")
}

// A console whose fleet lease another took lets every aircraft go without
// ending a flight. Nobody else can have flown one whose own lease it still
// held, so each is saved as it is for the new holder, whose lease stands.
func TestAConsoleThatLostTheFleetLeavesItToTheNewHolder(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	b, taking := newFlownConsole(t, prefix, "console-b")
	a.holder.tick(t.Context())
	a.board(t)
	lease, held := a.holder.held()
	require.True(t, held)
	_, err := taking.Supersede(t.Context(), lease)
	require.NoError(t, err)

	a.holder.renewed, a.holder.saved = time.Time{}, time.Time{}
	a.holder.tick(t.Context())
	assert.False(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Empty(t, a.fleet.IDs())
	saved, err := b.holder.store.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, lease.Epoch, saved[0].Epoch, "saved as the old holder's, so the new one's next save replaces it")
	_, _, stillHeld := taking.Holder(t.Context(), fleetLeaseID)
	assert.True(t, stillHeld, "and the new holder's lease is not given away")
	noSessionEnded(t, b.streams)
}

// A holder whose tick is held up keeps the fleet: the lease is renewed apart
// from it. In the 500-aircraft run of 30 December 2026 one tick outlasted the
// lease, and a second console flew a second fleet beside the first.
func TestTheFleetLeaseOutlastsATickThatIsHeldUp(t *testing.T) {
	t.Parallel()
	a := newConsole(t, redistest.Prefix(t), "console-a")
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	ctx, stop := context.WithCancel(t.Context())
	kept := make(chan error, 1)
	go func() { kept <- a.holder.keepLease(ctx) }()

	// No tick for two lifetimes of the lease.
	time.Sleep(2 * leaseFor)
	stop()
	require.NoError(t, <-kept)
	console, _, held := a.holder.leases.(*redisstore.OwnershipStore).Holder(t.Context(), fleetLeaseID)
	require.True(t, held, "the lease did not lapse")
	assert.Equal(t, "console-a", console)
	a.holder.tick(t.Context())
	assert.True(t, a.holder.Holding())
}

// A lease the keeper finds lost is handed over by the next tick.
func TestALeaseTheKeeperFindsLostIsHandedOverByTheTick(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	_, taking := newFlownConsole(t, prefix, "console-b")
	a.holder.tick(t.Context())
	a.board(t)
	lease, held := a.holder.held()
	require.True(t, held)
	_, err := taking.Supersede(t.Context(), lease)
	require.NoError(t, err)

	a.holder.renewed = time.Time{}
	require.True(t, a.holder.renew(t.Context(), time.Now()), "Redis answered")
	assert.True(t, a.holder.Holding(), "the keeper hands nothing over itself")
	a.holder.tick(t.Context())
	assert.False(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Equal(t, lease.Epoch, a.holder.lost[fleetLeaseID], "noted against that lease, not the next one claimed")
}

// A console that takes the fleet while the last holder still flies its
// aircraft counts them, and flies nothing new until they are its own: it
// cannot see them, and would fly a second fleet beside them.
func TestANewHolderFliesNothingNewWhileTheLastStillFliesItsOwn(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	b, taking := newFlownConsole(t, prefix, "console-b")
	a.holder.tick(t.Context())
	a.board(t)
	a.holder.saved = time.Time{}
	a.holder.tick(t.Context())
	lease, held := a.holder.held()
	require.True(t, held)
	mine, err := taking.Supersede(t.Context(), lease)
	require.NoError(t, err)
	b.holder.take(mine)
	b.holder.claimed(time.Now())

	b.holder.tick(t.Context())
	assert.Empty(t, b.cockpit.Aboard(), "console-a has it still")
	assert.Equal(t, 1, b.holder.elsewhere)

	a.holder.renewed = time.Time{}
	a.holder.tick(t.Context())
	require.False(t, a.holder.Holding())
	b.holder.tick(t.Context())
	assert.Equal(t, []string{taxiing.FlightID}, b.cockpit.Aboard())
	assert.Zero(t, b.holder.elsewhere)
}

// A console that finds its aircraft saved by a newer holder is not the holder
// any more, whatever its lease says, and stops flying them.
func TestAConsoleSupersededInTheSavesHandsTheFleetOver(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.holder.tick(t.Context())
	a.board(t)
	lease, _ := a.holder.held()
	written, err := a.holder.store.Save(t.Context(), taxiing.FlightID, lease.Epoch+1, []byte(`{"newer":true}`), nil, time.Now())
	require.NoError(t, err)
	require.True(t, written)

	a.holder.saved = time.Time{}
	a.holder.tick(t.Context())
	assert.False(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Empty(t, a.fleet.IDs())
	saved, err := a.holder.store.Load(t.Context())
	require.NoError(t, err)
	require.Len(t, saved, 1)
	assert.Equal(t, lease.Epoch+1, saved[0].Epoch, "the newer holder's save stands")
}

// A spawner that fails is tried again at its own pace, not on every tick, and
// its failure loses no aircraft.
func TestAFailingSpawnerIsTriedAgainAtItsOwnPace(t *testing.T) {
	t.Parallel()
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	store := &flownUnread{}
	a.holder.spawner = &spawner{flights: flight.New(store, holding{}, flight.FlightsConfig{})}
	a.holder.spawner.reset()
	now := time.Now()
	a.holder.now = func() time.Time { return now }
	a.holder.tick(t.Context())
	require.Equal(t, int64(1), store.reads.Load())
	a.flownBoard(t, scheduled)

	now = now.Add(spawnEvery - time.Second)
	a.holder.tick(t.Context())
	assert.Equal(t, int64(1), store.reads.Load(), "not due yet")
	now = now.Add(time.Second)
	a.holder.tick(t.Context())
	assert.Equal(t, int64(2), store.reads.Load())
	assert.True(t, a.holder.Holding())
	assert.Equal(t, []string{scheduled.FlightID}, a.cockpit.Aboard())
}

// An aircraft whose own lease the cockpit lost is another console's: this one
// stops flying it, its pilot and its spawner record go, and the rest of the
// fleet flies on.
func TestAnAircraftTheCockpitLostIsForgottenAlone(t *testing.T) {
	t.Parallel()
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.holder.spawner = &spawner{}
	a.holder.spawner.reset()
	a.board(t)
	a.flownBoard(t, scheduled)
	a.holder.spawner.adopt(taxiing.FlightID, spawnedAs{Timetable: 7})
	require.NoError(t, a.cockpit.Drop(t.Context(), taxiing.FlightID, "lease_lost"))

	a.holder.letGoLost(t.Context(), time.Now())
	assert.Equal(t, []string{scheduled.FlightID}, a.fleet.IDs())
	assert.Equal(t, map[string]aipilot.Aircraft{scheduled.FlightID: scheduled}, a.holder.aircraft())
	_, thinking := a.pilots.Snapshot(taxiing.FlightID)
	assert.False(t, thinking)
	_, spawned := a.holder.spawner.record(taxiing.FlightID)
	assert.False(t, spawned)
}

// One unreadable request does not hold up the ones behind it, and a flood of
// them is worked off requestsPerTick at a time so the lease is still renewed.
func TestOperatorRequestsAreServedInTurnAndInBounds(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	var served []string
	a.holder.serve = func(_ context.Context, request fleetRequest) { served = append(served, request.FlightID) }
	require.NoError(t, a.holder.store.Request(t.Context(), []byte(`not a request`)))
	for i := range requestsPerTick {
		body, err := json.Marshal(fleetRequest{Kind: requestLeave, FlightID: fmt.Sprintf("ai:op:%d", i)})
		require.NoError(t, err)
		require.NoError(t, a.holder.store.Request(t.Context(), body))
	}

	a.holder.serveRequests(t.Context())
	require.Len(t, served, requestsPerTick-1, "the unreadable one counts, and the last waits")
	assert.Equal(t, "ai:op:0", served[0], "oldest first")
	a.holder.serveRequests(t.Context())
	require.Len(t, served, requestsPerTick)
	assert.Equal(t, fmt.Sprintf("ai:op:%d", requestsPerTick-1), served[requestsPerTick-1])
}

// Requests that cannot be read are left in line for when they can be.
func TestOperatorRequestsWaitOutARedisThatIsAway(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, _ := newFlownConsole(t, prefix, "console-a")
	served := 0
	a.holder.serve = func(context.Context, fleetRequest) { served++ }
	working := a.holder.store
	require.NoError(t, working.Request(t.Context(), []byte(`{}`)))

	broken, client := flownStore(t, prefix)
	require.NoError(t, client.Close())
	a.holder.store = broken
	a.holder.serveRequests(t.Context())
	require.Zero(t, served)
	a.holder.store = working
	a.holder.serveRequests(t.Context())
	assert.Equal(t, 1, served)
}

// A console without the fleet has none to hand over: what it is told to let
// go, it keeps.
func TestAConsoleWithoutTheFleetHandsNothingOver(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.flownBoard(t, scheduled)
	a.holder.handOver(t.Context(), aipilot.ReasonConsoleStopping)
	assert.Equal(t, []string{scheduled.FlightID}, a.cockpit.Aboard())
}

// A handover Redis does not hear still lets the fleet go here, including an
// aircraft no cockpit held: the leases lapse by themselves, and two consoles
// flying one aircraft is the thing that must not happen.
func TestAHandoverRedisDoesNotHearStillLetsTheFleetGo(t *testing.T) {
	a, _ := newFlownConsole(t, redistest.Prefix(t), "console-a")
	a.holder.spawner = &spawner{}
	a.holder.spawner.reset()
	a.holder.spawned = time.Now() // this spawner reads no flights
	a.holder.tick(t.Context())
	require.True(t, a.holder.Holding())
	a.flownBoard(t, scheduled)
	a.holder.spawner.adopt(scheduled.FlightID, spawnedAs{Timetable: 101128})
	a.fleet.add("ai:op:NOBODY:1", flownParked(motion.Destination(worldWest, 90, 1)), "WEST", "EAST", nil, wire.TelemetrySnapshot{})

	unheard, cancel := context.WithCancel(t.Context())
	cancel()
	a.holder.handOver(unheard, "fleet_lost")
	assert.False(t, a.holder.Holding())
	assert.Empty(t, a.cockpit.Aboard())
	assert.Empty(t, a.fleet.IDs())
	assert.Empty(t, a.holder.aircraft())
	assert.Empty(t, a.holder.spawner.flown, "the next console may spawn the day again")
}
