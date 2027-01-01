package fleet

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// aConsole is the fleet's half of one console: its cockpit, pilots, fleet and
// holder, against a Redis other consoles share.
type aConsole struct {
	cockpit *aipilot.Cockpit
	pilots  *aipilot.Pilots
	fleet   *sky
	holder  *holder
	streams *redisstore.Streams
}

const leaseFor = time.Second

func newConsole(t *testing.T, prefix, name string) aConsole {
	t.Helper()
	return newConsoleFor(t, prefix, name, leaseFor)
}

// newConsoleFor is newConsole with leases that last as long as given.
func newConsoleFor(t *testing.T, prefix, name string, lasting time.Duration) aConsole {
	t.Helper()
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	own, err := redisstore.NewOwnershipStore(shared, name, lasting)
	require.NoError(t, err)
	store, err := redisstore.NewAIAircraftStore(shared, keptFor)
	require.NoError(t, err)
	streams := redisstore.NewStreams(shared)
	flying := newSky(nil, nil)
	pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: name,
		KeepOnStop: true, Kept: store.Kept, LeaseRenew: lasting / 4,
		Sleep: func(context.Context, time.Duration) error { return nil }},
		aipilot.PilotsConfig{Fly: flying.obey}, slog.Default())
	require.NoError(t, err)
	// A killed console's too: its aircraft would go on reading a Redis that is closed,
	// with no wait between two tries here, and slow every test after it.
	t.Cleanup(func() {
		for _, id := range cockpit.Aboard() {
			_ = cockpit.Drop(context.Background(), id, aipilot.ReasonConsoleStopping)
		}
	})
	holding := newHolder(own, newRoster(store, slog.Default()), cockpit, pilots, flying, nil, nil, nil)
	holding.renewEvery = lasting / 4
	return aConsole{cockpit: cockpit, pilots: pilots, fleet: flying, holder: holding, streams: streams}
}

var taxiing = aipilot.Aircraft{FlightID: "ai:op:ACA451:1", Callsign: "ACA451", ICAOType: "BCS3", ModeS: 0xc10001}

// board puts an aircraft taxiing at Ottawa on a console that flies the fleet,
// retuned and squawking, with an instruction its pilot owes a readback of.
func (c *aConsole) board(t *testing.T) {
	t.Helper()
	start := motion.At(45.32, -75.66)
	parked := motion.Parked(start, 90, 374, motion.PerformanceOf("BCS3"))
	parked.Taxi([]motion.Point{start, motion.Destination(start, 90, 2)}, nil)
	c.fleet.add(taxiing.FlightID, parked, "CYOW", "CYYZ", nil,
		wire.TelemetrySnapshot{COM1FreqMHz: 121.9, ActiveCOM: 1, TransponderCode: 1200, AirportID: "CYOW"})
	require.NoError(t, c.cockpit.Board(t.Context(), taxiing, c.fleet.position(taxiing.FlightID)))
	c.holder.boarded(taxiing)
	require.True(t, c.cockpit.Tune(taxiing.FlightID, 118_800_000))
	require.True(t, c.cockpit.Squawk(taxiing.FlightID, "4776"))
	c.pilots.Heard(aipilot.Heard{FlightID: taxiing.FlightID, Generation: 3, At: time.Now(),
		Elements: []contract.Element{contract.Actionless(contract.ElementHoldPosition)}})
}

func fly(c aConsole, d time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	_ = c.fleet.run(ctx)
}

// takenOver asserts console b flies the aircraft on as the one before it left it.
func takenOver(t *testing.T, b aConsole, was motion.State) {
	t.Helper()
	assert.Contains(t, b.cockpit.Aboard(), taxiing.FlightID)
	radio, ok := b.cockpit.Radio(taxiing.FlightID)
	require.True(t, ok)
	assert.Equal(t, aipilot.Radio{Tuned: 118_800_000, Squawk: 4776}, radio, "the radios where the pilot set them")
	mind, ok := b.pilots.Snapshot(taxiing.FlightID)
	require.True(t, ok)
	assert.Equal(t, []contract.Element{contract.Actionless(contract.ElementHoldPosition)}, mind.Owed,
		"the same pilot, still owing what it heard")
	state, ok := b.fleet.state(taxiing.FlightID)
	require.True(t, ok)
	assert.Equal(t, motion.PhaseTaxiing, state.Flight.Phase)
	assert.Less(t, motion.DistanceNM(was.Position, state.Flight.State.Position)*motion.MetresPerNM, 100.0,
		"where it was, not back at its stand")
}

func noSessionEnded(t *testing.T, streams *redisstore.Streams) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, streams.EnsureGroup(ctx, flight.SessionEndedStream, "test"))
	deliveries, err := streams.ReadNew(ctx, flight.SessionEndedStream, "test", "t", 16, 50*time.Millisecond)
	require.NoError(t, err)
	for _, d := range deliveries {
		assert.NotEqual(t, event.TypeFlightSessionEnded, d.Event.Type, "nobody's flight ended")
	}
}

// A console that stops hands its fleet over: the next flies each aircraft on
// from where it was, under the same flight, and no session ends.
func TestAStoppingConsoleHandsItsFleetOver(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, b := newConsole(t, prefix, "console-a"), newConsole(t, prefix, "console-b")
	ctx := t.Context()
	a.holder.tick(ctx)
	require.True(t, a.holder.Holding())
	b.holder.tick(ctx)
	require.False(t, b.holder.Holding(), "one console flies the fleet")

	a.board(t)
	fly(a, 500*time.Millisecond)
	was, _ := a.fleet.Position(taxiing.FlightID)
	a.holder.handOver(ctx, aipilot.ReasonConsoleStopping)
	assert.Empty(t, a.cockpit.Aboard())

	b.holder.tick(ctx)
	require.True(t, b.holder.Holding(), "the next console takes the fleet at once")
	takenOver(t, b, was)
	noSessionEnded(t, b.streams)
	b.holder.handOver(ctx, aipilot.ReasonConsoleStopping)
}

// A console that is killed hands nothing over. Its leases lapse, and the next
// holder flies its aircraft on from their last save.
func TestAKilledConsolesFleetIsFlownOn(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, b := newConsole(t, prefix, "console-a"), newConsole(t, prefix, "console-b")
	ctx := t.Context()
	a.holder.tick(ctx)
	require.True(t, a.holder.Holding())
	a.board(t)
	fly(a, 300*time.Millisecond)
	a.holder.saved = time.Time{}
	a.holder.tick(ctx) // saves
	was, _ := a.fleet.Position(taxiing.FlightID)
	// Killed: nothing renews its leases, and nothing hands anything over.

	require.Eventually(t, func() bool {
		b.holder.tick(ctx)
		return len(b.cockpit.Aboard()) == 1
	}, 5*time.Second, 100*time.Millisecond)
	takenOver(t, b, was)
	noSessionEnded(t, b.streams)

	// The dead console's save, arriving late, is refused.
	lease, held := a.holder.held()
	require.True(t, held)
	written, err := a.holder.store.Save(ctx, taxiing.FlightID, lease.Epoch, []byte(`{}`), nil, time.Now())
	require.NoError(t, err)
	assert.False(t, written)
	b.holder.handOver(ctx, aipilot.ReasonConsoleStopping)
}

var scheduled = aipilot.Aircraft{FlightID: "ai:tt:101128:20261201", Callsign: "RPA3569", ICAOType: "E75L", ModeS: 0xc18000}

// keptSpawned is the spawner record console c last saved for a flight.
func keptSpawned(t *testing.T, c aConsole, flightID string) *spawnedAs {
	t.Helper()
	saved, err := c.holder.store.Load(t.Context())
	require.NoError(t, err)
	for _, record := range saved {
		if record.FlightID != flightID {
			continue
		}
		var k kept
		require.NoError(t, json.Unmarshal(record.Body, &k))
		return k.Spawned
	}
	t.Fatalf("%s not saved", flightID)
	return nil
}

// A timetable flight saved with no spawner record, by a console that had no
// timetable, is still the spawner's to let go: the next console takes it from
// the flight ID, and a console without a spawner carries the record through
// its own saves rather than stripping it.
func TestATimetableFlightKeepsItsSpawnerRecordAcrossConsoles(t *testing.T) {
	prefix := redistest.Prefix(t)
	a, b := newConsole(t, prefix, "console-a"), newConsole(t, prefix, "console-b")
	ctx := t.Context()
	a.holder.tick(ctx)
	require.True(t, a.holder.Holding())
	start := motion.At(45.32, -75.66)
	a.fleet.add(scheduled.FlightID, motion.Parked(start, 90, 374, motion.PerformanceOf("E75L")), "KORD", "CYOW", nil,
		wire.TelemetrySnapshot{COM1FreqMHz: 121.9, ActiveCOM: 1, AirportID: "CYOW"})
	require.NoError(t, a.cockpit.Board(ctx, scheduled, a.fleet.position(scheduled.FlightID)))
	a.holder.boarded(scheduled)
	a.holder.saved = time.Time{}
	a.holder.tick(ctx)
	assert.Nil(t, keptSpawned(t, a, scheduled.FlightID), "a console with no spawner knows nothing to save")
	a.holder.handOver(ctx, aipilot.ReasonConsoleStopping)

	b.holder.tick(ctx)
	require.True(t, b.holder.Holding())
	require.Contains(t, b.cockpit.Aboard(), scheduled.FlightID)
	b.holder.saved = time.Time{}
	b.holder.tick(ctx)
	assert.Equal(t, &spawnedAs{Timetable: 101128}, keptSpawned(t, b, scheduled.FlightID),
		"the record carried through a console with no spawner")

	b.holder.handOver(ctx, aipilot.ReasonConsoleStopping)
	c := newConsole(t, prefix, "console-c")
	c.holder.spawner = &spawner{}
	c.holder.spawner.reset()
	c.holder.spawned = time.Now() // adopting only: this spawner reads no flights
	c.holder.tick(ctx)
	require.Contains(t, c.cockpit.Aboard(), scheduled.FlightID)
	as, found := c.holder.spawner.record(scheduled.FlightID)
	require.True(t, found, "the spawner lets it go as one it spawned")
	assert.Equal(t, int64(101128), as.Timetable)
	c.holder.handOver(ctx, aipilot.ReasonConsoleStopping)
}

func TestTimetableOf(t *testing.T) {
	id, ok := timetableOf("ai:tt:101128:20261201")
	assert.True(t, ok)
	assert.Equal(t, int64(101128), id)
	for _, other := range []string{"ai:op:ACA451:1", "ai:tt:x:20261201", "ai:tt:", "plugin:abc", ""} {
		_, ok := timetableOf(other)
		assert.False(t, ok, other)
	}
}
