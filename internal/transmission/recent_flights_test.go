package transmission_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// tower is who is flying, and a console's clock, both moved by the test. It
// counts how often everybody is listed.
type tower struct {
	mu      sync.Mutex
	now     time.Time
	records []flight.Record
	err     error
	lists   int
	// takes is how long a list takes to read.
	takes time.Duration
}

func (w *tower) Get(_ context.Context, id string) (flight.Record, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, record := range w.records {
		if record.ID == id {
			return record, true, nil
		}
	}
	return flight.Record{}, false, nil
}

func (w *tower) List(context.Context) ([]flight.Record, error) {
	w.mu.Lock()
	w.lists++
	records, err, takes := slices.Clone(w.records), w.err, w.takes
	w.mu.Unlock()
	time.Sleep(takes)
	return records, err
}

func (w *tower) clock() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

// change alters what is there under the lock, and answers how often everybody
// has been listed so far.
func (w *tower) change(alter func()) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if alter != nil {
		alter()
	}
	return w.lists
}

const aiAddressee = flight.SimulatedPrefix + "JZA450"

// waiting is a console with a transmission in line on each of many stations,
// all on one channel that is in use.
type waiting struct {
	t        *testing.T
	flying   *tower
	streams  *redisstore.Streams
	worker   *transmission.Worker
	stations int
	lap      int
}

func newWaiting(t *testing.T, stations int, flying *tower) *waiting {
	t.Helper()
	client := sharedRedis(t)
	occupancy := redisstore.NewOccupancyStore(client)
	streams := redisstore.NewStreams(client)
	worker, err := transmission.NewWorker(flying, redisstore.NewGenerationStore(client),
		redisstore.NewTransmissionLedgerStore(client, 0), streams, transmission.WorkerConfig{
			Consumer: "console-a", Arbiter: redisstore.NewAirtimeStore(client, 0), Occupancy: occupancy, Now: flying.clock,
		}, quietLog())
	require.NoError(t, err)
	require.NoError(t, occupancy.Occupy(t.Context(), airtimeChannel, channel.Site{},
		channel.PilotHolder("another"), flying.clock().Add(time.Minute)))
	return &waiting{t: t, flying: flying, streams: streams, worker: worker, stations: stations}
}

// look decides something more on every station at once, so that each looks at
// its channel.
func (w *waiting) look() {
	w.t.Helper()
	w.lap++
	var all sync.WaitGroup
	for s := range w.stations {
		id := fmt.Sprintf("said-%d-%d", w.lap, s)
		decided, err := event.New(id, event.TypeControllerOutcome, w.flying.clock(), atcruntime.OutcomeEvent{
			InputEventID: id + ":input", Role: contract.RoleGround, FlightID: aiAddressee, StationID: fmt.Sprint("GND_", s),
			Outcome: contract.Outcome{Transmission: &contract.Transmission{ID: id, Role: contract.RoleGround,
				StationID: fmt.Sprint("GND_", s), FrequencyHz: airtimeChannel, Category: contract.CategoryInstruction, Text: "Hold position."}},
		})
		require.NoError(w.t, err)
		decided.FlightID = aiAddressee
		all.Go(func() {
			assert.NoError(w.t, w.worker.Process(w.t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround),
				event.Delivery{Event: decided}))
		})
	}
	all.Wait()
}

func (w *waiting) said() int {
	w.t.Helper()
	aired, err := w.streams.Tail(w.t.Context(), transmission.AiredStream, 1000)
	require.NoError(w.t, err)
	return len(aired)
}

func aTower(records ...string) *tower {
	now := time.Now().UTC().Truncate(time.Millisecond)
	flying := &tower{now: now, takes: 20 * time.Millisecond}
	for _, id := range records {
		flying.records = append(flying.records, tunedIn(now, id, airtimeChannel))
	}
	return flying
}

// Every station waiting for its channel asks who hears it, several times a
// second. They share one list of flights, for one look and no longer by the
// console's own clock.
func TestStationsWaitingForAChannelShareOneListOfFlights(t *testing.T) {
	flying := aTower(aiAddressee, "real")
	w := newWaiting(t, 30, flying)
	w.look()
	assert.Equal(t, 1, flying.change(nil), "asking together, they wait for one read")
	flying.change(func() { flying.now = flying.now.Add(199 * time.Millisecond) })
	w.look()
	assert.Equal(t, 1, flying.change(nil))
	flying.change(func() { flying.now = flying.now.Add(time.Millisecond) })
	w.look()
	assert.Equal(t, 2, flying.change(nil), "at 200 ms it is read again")
	assert.Zero(t, w.said(), "the channel is still in use")
}

// A pilot who tunes in is not talked over: that nobody hears a channel is never
// taken from the shared list, however new it is.
func TestAPilotWhoHasJustTunedInIsSeenAtOnce(t *testing.T) {
	flying := aTower(aiAddressee)
	w := newWaiting(t, 1, flying)
	w.look()
	require.Equal(t, 1, w.said(), "with nobody listening it does not wait for the channel")

	flying.change(func() { flying.records = append(flying.records, tunedIn(flying.now, "real", airtimeChannel)) })
	w.look()
	assert.Equal(t, 1, w.said(), "somebody hears the channel now, and it is in use")
}

// A list that could not be read is not kept: until one can be, the channel is
// taken to be heard, and the next station to ask reads again.
func TestAListThatCouldNotBeReadIsNotShared(t *testing.T) {
	flying := aTower(aiAddressee)
	flying.err = errors.New("redis is away")
	w := newWaiting(t, 1, flying)
	w.look()
	assert.Zero(t, w.said())
	before := flying.change(func() { flying.err = nil })
	w.look()
	assert.Greater(t, flying.change(nil), before)
	assert.Equal(t, 2, w.said(), "nobody is listening, so both go")
}
