package aipilot_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

type records []flight.Record

func (r records) List(context.Context) ([]flight.Record, error) { return r, nil }

// ended is every session end a cockpit reported, and why.
type ended struct {
	mu      sync.Mutex
	reasons map[string][]string
}

func (e *ended) note(_ context.Context, flightID, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reasons[flightID] = append(e.reasons[flightID], reason)
}

func (e *ended) of(flightID string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.reasons[flightID]...)
}

type console struct {
	cockpit *aipilot.Cockpit
	streams *redisstore.Streams
}

// consoles are cockpits on two consoles sharing one Redis, each seeing the
// same flight records.
func consoles(t *testing.T, list records, told *ended) (console, console) {
	t.Helper()
	prefix := redistest.Prefix(t)
	open := func(name string) console {
		shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: prefix})
		require.NoError(t, err)
		t.Cleanup(func() { _ = shared.Close() })
		own, err := redisstore.NewOwnershipStore(shared, name, 0)
		require.NoError(t, err)
		ends, err := redisstore.NewClaimStore(shared, "ai-session-ended", time.Hour)
		require.NoError(t, err)
		streams := redisstore.NewStreams(shared)
		cockpit, err := aipilot.NewCockpit(own, streams, aipilot.CockpitConfig{
			Consumer: name, TelemetryEvery: 50 * time.Millisecond, SweepEvery: 20 * time.Millisecond,
			Ends: ends, Flights: list, Ended: told.note,
			Sleep: func(context.Context, time.Duration) error { return nil },
		}, nil)
		require.NoError(t, err)
		return console{cockpit: cockpit, streams: streams}
	}
	return open("console-a"), open("console-b")
}

// sessionEnds is every session end on the stream, from the start.
func sessionEnds(t *testing.T, streams *redisstore.Streams) []flight.SessionEnded {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, streams.EnsureGroup(ctx, flight.SessionEndedStream, "test"))
	var out []flight.SessionEnded
	for {
		deliveries, err := streams.ReadNew(ctx, flight.SessionEndedStream, "test", "t", 16, 50*time.Millisecond)
		require.NoError(t, err)
		if len(deliveries) == 0 {
			return out
		}
		for _, d := range deliveries {
			if d.Event.Type == event.TypeFlightSessionEnded {
				out = append(out, decode[flight.SessionEnded](t, d.Event))
			}
		}
	}
}

// An AI aircraft that leaves is never coming back as the same flight, so its
// session ends for every position. A disconnect alone looks like a real pilot's
// redial, which every position waits through.
func TestAnAircraftThatLeavesEndsItsSession(t *testing.T) {
	told := &ended{reasons: map[string][]string{}}
	a, _ := consoles(t, nil, told)
	ctx := context.Background()
	require.NoError(t, a.cockpit.Board(ctx, aircraft, parked))
	require.NoError(t, a.cockpit.Leave(ctx, aircraft.FlightID, aipilot.ReasonConsoleStopping))

	ends := sessionEnds(t, a.streams)
	require.Len(t, ends, 1)
	assert.Equal(t, aircraft.FlightID, ends[0].FlightID)
	assert.Equal(t, "ai_console_stopping", ends[0].Reason)
	assert.Equal(t, []string{aipilot.ReasonConsoleStopping}, told.of(aircraft.FlightID))
}

// A console that is killed never leaves. Another finds its aircraft with no
// lease and nothing heard from them, and ends each session once, however many
// consoles are looking.
func TestAFlightWhoseConsoleDiedIsEndedOnce(t *testing.T) {
	now := time.Now()
	dead := flight.Record{ID: "ai:tt:5385:20261126", ConnectedAt: now.Add(-10 * time.Minute), ObservedAt: now.Add(-time.Minute)}
	list := records{
		dead,
		// Disconnected, but still reporting a moment ago: not yet.
		{ID: "ai:tt:1:20261126", ConnectedAt: now.Add(-10 * time.Minute), ObservedAt: now},
		// Somebody flies it.
		{ID: "ai:tt:2:20261126", Connected: true, ConnectedAt: now.Add(-10 * time.Minute), ObservedAt: now.Add(-time.Minute)},
		// A real pilot's session is never ended by the sweep.
		{ID: "EGLL-1", ConnectedAt: now.Add(-10 * time.Minute), ObservedAt: now.Add(-time.Minute)},
	}
	told := &ended{reasons: map[string][]string{}}
	a, b := consoles(t, list, told)
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	for _, c := range []console{a, b} {
		running.Go(func() { _ = c.cockpit.Run(ctx) })
	}
	require.Eventually(t, func() bool { return len(told.of(dead.ID)) > 0 }, 3*time.Second, 10*time.Millisecond)
	time.Sleep(150 * time.Millisecond) // several more sweeps, on both
	cancel()
	running.Wait()

	ends := sessionEnds(t, a.streams)
	require.Len(t, ends, 1, "one end, not one per console per sweep")
	assert.Equal(t, dead.ID, ends[0].FlightID)
	assert.Equal(t, "ai_"+aipilot.ReasonAbandoned, ends[0].Reason)
	assert.Equal(t, []string{aipilot.ReasonAbandoned}, told.of(dead.ID))
}

// stuck is a list of flights that does not answer until it is let go, whatever
// time its caller allows.
type stuck struct{ letGo chan struct{} }

func (s *stuck) List(context.Context) ([]flight.Record, error) {
	<-s.letGo
	return nil, context.DeadlineExceeded
}

// The sweep reads every flight and can take as long as Redis does. The leases
// of the aircraft aboard are renewed beside it, so a sweep that hangs costs no
// aircraft.
func TestASweepThatHangsCostsNoAircraftItsLease(t *testing.T) {
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	const leaseFor = 400 * time.Millisecond
	own, err := redisstore.NewOwnershipStore(shared, "console-a", leaseFor)
	require.NoError(t, err)
	ends, err := redisstore.NewClaimStore(shared, "ai-session-ended", time.Hour)
	require.NoError(t, err)
	hung := &stuck{letGo: make(chan struct{})}
	cockpit, err := aipilot.NewCockpit(own, redisstore.NewStreams(shared), aipilot.CockpitConfig{
		Consumer: "console-a", TelemetryEvery: 50 * time.Millisecond, LeaseRenew: leaseFor / 4,
		SweepEvery: 20 * time.Millisecond, Ends: ends, Flights: hung,
		Sleep: func(context.Context, time.Duration) error { return nil },
	}, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { _ = cockpit.Run(ctx) })
	require.NoError(t, cockpit.Board(ctx, aircraft, parked))
	time.Sleep(3 * leaseFor)
	console, _, held := own.Holder(ctx, aircraft.FlightID)
	assert.True(t, held, "renewed while the sweep hangs")
	assert.Equal(t, "console-a", console)
	assert.Contains(t, cockpit.Aboard(), aircraft.FlightID)
	close(hung.letGo)
	cancel()
	running.Wait()
}
