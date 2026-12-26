package transmission_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

const keepsUpWithin = 5 * time.Second

// far is an arbiter some way off, as a busy Redis is, that counts what it is
// asked and whether two goroutines ever worked one station at once.
type far struct {
	*redisstore.AirtimeStore
	away   time.Duration
	claims atomic.Int32
	held   sync.Map
	twice  atomic.Bool
	// stuck is a station whose line cannot be read until it is let go.
	stuck string
	letGo chan struct{}
}

func (f *far) Claim(ctx context.Context, station, consumer string, lease time.Duration) (bool, error) {
	f.claims.Add(1)
	time.Sleep(f.away)
	held, err := f.AirtimeStore.Claim(ctx, station, consumer, lease)
	if held {
		if _, already := f.held.LoadOrStore(station, true); already {
			f.twice.Store(true)
		}
	}
	return held, err
}

func (f *far) Next(ctx context.Context, station, consumer string) (transmission.Waiting, bool, error) {
	if station == f.stuck {
		select {
		case <-f.letGo:
		case <-ctx.Done():
			return transmission.Waiting{}, false, ctx.Err()
		}
	}
	time.Sleep(f.away)
	return f.AirtimeStore.Next(ctx, station, consumer)
}

func (f *far) Yield(ctx context.Context, station, consumer string) error {
	f.held.Delete(station)
	time.Sleep(f.away)
	return f.AirtimeStore.Yield(ctx, station, consumer)
}

// acks counts the calls that acknowledge something.
type acks struct {
	*redisstore.Streams
	calls atomic.Int32
}

func (a *acks) Ack(ctx context.Context, stream, group string, ids ...string) error {
	a.calls.Add(1)
	return a.Streams.Ack(ctx, stream, group, ids...)
}

// everywhere is any flight, listening on the channel under test.
type everywhere struct{ at time.Time }

func (e *everywhere) Get(_ context.Context, id string) (flight.Record, bool, error) {
	return tunedIn(e.at, id, airtimeChannel), true, nil
}

type field struct {
	t       *testing.T
	client  *redisstore.Client
	streams *acks
	arbiter *far
	now     time.Time
}

func newField(t *testing.T, away time.Duration) *field {
	t.Helper()
	client := sharedRedis(t)
	return &field{t: t, client: client, streams: &acks{Streams: redisstore.NewStreams(client)},
		arbiter: &far{AirtimeStore: redisstore.NewAirtimeStore(client, 0), away: away, letGo: make(chan struct{})},
		now:     time.Now().UTC().Truncate(time.Millisecond)}
}

func (f *field) start(consumer string, log *slog.Logger) {
	f.t.Helper()
	worker, err := transmission.NewWorker(&everywhere{at: f.now}, redisstore.NewGenerationStore(f.client),
		redisstore.NewTransmissionLedgerStore(f.client, 0), f.streams, transmission.WorkerConfig{
			Consumer: consumer, Arbiter: f.arbiter, Now: func() time.Time { return f.now },
			Pace: event.Pace{ReadBlock: 20 * time.Millisecond},
		}, log)
	require.NoError(f.t, err)
	ctx, stop := context.WithCancel(f.t.Context())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	f.t.Cleanup(func() { stop(); assert.NoError(f.t, <-done) })
}

// decide commits an outcome of role, saying text on station, or nothing.
func (f *field) decide(role contract.Role, id, station, text string) {
	f.t.Helper()
	outcome := atcruntime.OutcomeEvent{InputEventID: id + ":input", Role: role, FlightID: "ai:" + id, StationID: station}
	if text != "" {
		outcome.Outcome.Transmission = &contract.Transmission{ID: id, Role: role, StationID: station,
			FrequencyHz: airtimeChannel, Category: contract.CategoryInstruction, Text: text}
	}
	envelope, err := event.New(id, event.TypeControllerOutcome, f.now, outcome)
	require.NoError(f.t, err)
	envelope.FlightID = outcome.FlightID
	_, err = f.streams.Publish(f.t.Context(), atcruntime.ControllerOutcomeStream(role), envelope)
	require.NoError(f.t, err)
}

// aired is the ID of everything said so far, in the order it was.
func (f *field) aired() []string {
	f.t.Helper()
	said, err := f.streams.Tail(f.t.Context(), transmission.AiredStream, 1000)
	require.NoError(f.t, err)
	ids := make([]string, 0, len(said))
	for _, delivery := range said {
		outcome, ok := event.Read[atcruntime.OutcomeEvent](delivery.Event, delivery.Event.Type)
		require.True(f.t, ok)
		ids = append(ids, outcome.Outcome.Transmission.ID)
	}
	return ids
}

func (f *field) unread(role contract.Role) int64 {
	f.t.Helper()
	stats, err := f.streams.Stats(f.t.Context(), atcruntime.ControllerOutcomeStream(role))
	require.NoError(f.t, err)
	for _, stat := range stats {
		for _, group := range stat.Groups {
			if group.Group == transmission.ConsumerGroup {
				return group.Lag + group.Pending
			}
		}
	}
	return -1
}

// A console that has spoken on many stations still reads what controllers
// decide as it is decided. It used to ask for the microphone of every station
// it had ever queued for between two reads.
func TestStationsSpokenOnBeforeDoNotDelayWhatIsDecidedNow(t *testing.T) {
	f := newField(t, 2*time.Millisecond)
	f.start("console-a", quietLog())
	const stations, silent = 100, 1500
	for i := range stations {
		f.decide(contract.RoleApproach, fmt.Sprint("first-", i), fmt.Sprint("APP_", i), "climb")
	}
	require.Eventually(t, func() bool { return len(f.aired()) == stations }, 4*keepsUpWithin, 20*time.Millisecond)
	claims := f.arbiter.claims.Load()

	for i := range silent {
		f.decide(contract.RoleCenter, fmt.Sprint("silent-", i), "CTR", "")
	}
	f.decide(contract.RoleCenter, "last", "CTR", "descend")
	started := time.Now()
	require.Eventually(t, func() bool { return len(f.aired()) == stations+1 }, 4*keepsUpWithin, 5*time.Millisecond)
	assert.Less(t, time.Since(started), 2*time.Second, "what was decided last waited behind outcomes that say nothing")
	require.Eventually(t, func() bool { return f.unread(contract.RoleCenter) == 0 }, keepsUpWithin, 5*time.Millisecond)

	assert.Less(t, f.arbiter.claims.Load()-claims, int32(20), "stations with nothing to say are left alone")
}

// Nearly every outcome says nothing, and those waiting are acknowledged
// together. One that speaks is not kept from the air by the ones behind it.
func TestOutcomesThatSayNothingAreAcknowledgedTogether(t *testing.T) {
	f := newField(t, 0)
	for i := range 500 {
		f.decide(contract.RoleCenter, fmt.Sprint("silent-", i), "CTR", "")
	}
	f.decide(contract.RoleCenter, "spoken", "CTR", "descend")
	f.start("console-a", quietLog())
	require.Eventually(t, func() bool { return len(f.aired()) == 1 && f.unread(contract.RoleCenter) == 0 },
		keepsUpWithin, 5*time.Millisecond)
	assert.LessOrEqual(t, f.streams.calls.Load(), int32(5))
}

// A station that cannot be worked holds up neither another station nor the
// reading of what is decided next.
func TestOneStationInTroubleDelaysNoOther(t *testing.T) {
	f := newField(t, 0)
	f.arbiter.stuck = "GND"
	f.start("console-a", quietLog())
	f.decide(contract.RoleGround, "held", "GND", "taxi")
	require.Eventually(t, func() bool { return f.arbiter.claims.Load() > 0 }, keepsUpWithin, time.Millisecond)
	f.decide(contract.RoleGround, "second", "GND_2", "taxi")
	f.decide(contract.RoleTower, "third", "TWR", "cleared")
	require.Eventually(t, func() bool { return len(f.aired()) == 2 }, keepsUpWithin, 5*time.Millisecond)
	assert.ElementsMatch(t, []string{"second", "third"}, f.aired())
	close(f.arbiter.letGo)
	require.Eventually(t, func() bool { return len(f.aired()) == 3 }, keepsUpWithin, 5*time.Millisecond)
}

// Each transmission is said once however many consoles share the stations, and
// one console says a station's in the order they were decided.
func TestEachStationIsSaidOnceAndInOrder(t *testing.T) {
	for _, consoles := range []int{1, 2} {
		t.Run(fmt.Sprint(consoles, " consoles"), func(t *testing.T) {
			f := newField(t, time.Millisecond)
			const stations, each = 8, 12
			for n := range each {
				for s := range stations {
					f.decide(contract.RoleGround, fmt.Sprintf("%d-%02d", s, n), fmt.Sprint("GND_", s), "taxi")
				}
				f.now = f.now.Add(time.Millisecond)
			}
			for i := range consoles {
				f.start(fmt.Sprint("console-", i), quietLog())
			}
			require.Eventually(t, func() bool { return len(f.aired()) >= stations*each }, 4*keepsUpWithin, 20*time.Millisecond)
			time.Sleep(100 * time.Millisecond)

			assert.False(t, f.arbiter.twice.Load(), "a station had two microphones")
			said, by := f.aired(), map[string][]string{}
			assert.Len(t, said, stations*each, "nothing is said twice")
			for _, id := range said {
				station, _, _ := strings.Cut(id, "-")
				by[station] = append(by[station], id)
			}
			for station, ids := range by {
				assert.Len(t, slices.Compact(slices.Sorted(slices.Values(ids))), each)
				if consoles == 1 {
					assert.True(t, slices.IsSorted(ids), "station %s: %v", station, ids)
				}
			}
		})
	}
}

// A line another console holds the microphone of is tried again without
// anything new being decided there.
func TestAStationAnotherConsoleHeldIsTriedAgain(t *testing.T) {
	f := newField(t, 0)
	held, err := f.arbiter.AirtimeStore.Claim(t.Context(), "GND", "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	f.start("console-a", quietLog())
	f.decide(contract.RoleGround, "waits", "GND", "taxi")
	require.Eventually(t, func() bool { return f.arbiter.claims.Load() > 2 }, keepsUpWithin, time.Millisecond)
	assert.Empty(t, f.aired())
	require.NoError(t, f.arbiter.AirtimeStore.Yield(t.Context(), "GND", "console-b"))
	require.Eventually(t, func() bool { return len(f.aired()) == 1 }, keepsUpWithin, 5*time.Millisecond)
}

// Outcomes trimmed off their stream before they were read are lost, and the
// console says so.
func TestOutcomesDroppedUnreadAreReported(t *testing.T) {
	f := newField(t, 0)
	stream := atcruntime.ControllerOutcomeStream(contract.RoleTower)
	require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, transmission.ConsumerGroup))
	for i := range 10 {
		f.decide(contract.RoleTower, fmt.Sprint("read-", i), "TWR", "")
	}
	_, err := f.streams.ReadNew(t.Context(), stream, transmission.ConsumerGroup, "gone", 4, time.Millisecond)
	require.NoError(t, err)
	dropped, err := f.streams.Dropped(t.Context(), stream, transmission.ConsumerGroup)
	require.NoError(t, err)
	require.Zero(t, dropped, "nothing is lost while it can still be read")
	require.NoError(t, f.client.Raw().XTrimMaxLen(t.Context(), f.client.Key("stream", stream), 3).Err())

	var said lockedLog
	f.start("console-a", slog.New(slog.NewTextHandler(&said, nil)))
	require.Eventually(t, func() bool {
		return bytes.Contains(said.Bytes(), []byte("at_least=3")) && bytes.Contains(said.Bytes(), []byte("level=ERROR"))
	}, keepsUpWithin, 5*time.Millisecond, "of six unread, three are left")
	require.Eventually(t, func() bool {
		dropped, err := f.streams.Dropped(t.Context(), stream, transmission.ConsumerGroup)
		return err == nil && dropped == 0
	}, keepsUpWithin, 5*time.Millisecond, "and once it has read on, it is not said again")
}

type lockedLog struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedLog) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Clone(l.text.Bytes())
}

func quietLog() *slog.Logger { return slog.New(slog.DiscardHandler) }
