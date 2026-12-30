package activation_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// troubled is flights of which one cannot be read: slowly, or not at all.
type troubled struct {
	flights
	flightID string
	slow     chan struct{}
	failing  atomic.Bool
	// asking is how many times the flight is being read at this moment, and
	// twice whether that was ever more than one.
	asking atomic.Int32
	twice  atomic.Bool
}

func (f *troubled) Get(ctx context.Context, flightID string) (flight.Record, bool, error) {
	if flightID == f.flightID {
		if f.asking.Add(1) > 1 {
			f.twice.Store(true)
		}
		defer f.asking.Add(-1)
		if f.failing.Load() {
			return flight.Record{}, false, errDown
		}
		if f.slow != nil {
			select {
			case <-f.slow:
			case <-ctx.Done():
				return flight.Record{}, false, ctx.Err()
			}
		}
	}
	return f.flights.Get(ctx, flightID)
}

// busy is a worker following real streams, with a flight for every ID.
type busy struct {
	t       *testing.T
	client  *redisstore.Client
	streams *redisstore.Streams
	flights *troubled
	noted   *interest
}

func newBusy(t *testing.T, flightIDs ...string) *busy {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	known, noted := flights{}, newInterest()
	for _, id := range flightIDs {
		known[id] = flight.Record{ID: id, AirportID: "CYOW", ActiveFrequencyHz: groundChannel, ObservedAt: flying,
			Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true}}
		require.NoError(t, noted.Note(t.Context(), id, contract.RoleGround, "", ""))
	}
	return &busy{t: t, client: client, streams: redisstore.NewStreams(client),
		flights: &troubled{flights: known}, noted: noted}
}

// start runs the worker, and is what stops it and waits for it.
func (b *busy) start(claimIdle time.Duration) (stop func()) {
	b.t.Helper()
	worker, err := activation.NewWorker(b.flights, &grounds{}, pictures{}, newTimers(), b.noted, b.streams,
		activation.WorkerConfig{Consumer: "console-b", ClaimIdle: claimIdle, ReadBlock: 20 * time.Millisecond}, quiet())
	require.NoError(b.t, err)
	run, cancel := context.WithCancel(b.t.Context())
	done := make(chan error, 1)
	go func() { done <- worker.Run(run) }()
	var once sync.Once
	stop = func() { once.Do(func() { cancel(); assert.NoError(b.t, <-done) }) }
	b.t.Cleanup(stop)
	return stop
}

// grounds is one Ground at every field. Unlike stations it records nothing, so
// several flights can ask at once.
type grounds struct{ stations }

func (*grounds) Resolve(context.Context, string, contract.Role, contract.FrequencyHz) (contract.StationView, bool, error) {
	return contract.StationView{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel}, true, nil
}

func (b *busy) report(flightID string) { b.reportAt(flightID, flying) }

func (b *busy) reportAt(flightID string, at time.Time) {
	b.t.Helper()
	envelope, err := event.New(fmt.Sprintf("%s:telemetry-%d", flightID, at.UnixMilli()), event.TypePluginTelemetry, at,
		gateway.TelemetryReport{FlightID: flightID, ObservedAt: at})
	require.NoError(b.t, err)
	// The flight is named in the report and not on the envelope, as a console
	// before #1567 sends a real pilot's.
	_, err = b.streams.Publish(b.t.Context(), gateway.TelemetryStream, envelope)
	require.NoError(b.t, err)
}

// shown is the flights Ground has been shown so far.
func (b *busy) shown() []string {
	b.t.Helper()
	entries, err := b.client.Raw().XRange(b.t.Context(),
		b.client.Key("stream", atcruntime.ControllerPilotStream(contract.RoleGround)), "-", "+").Result()
	require.NoError(b.t, err)
	var out []string
	for _, entry := range entries {
		for id := range b.flights.flights {
			if bytes.Contains(fmt.Append(nil, entry.Values), []byte(id+":world:")) {
				out = append(out, id)
			}
		}
	}
	return out
}

func (b *busy) pending() int64 {
	b.t.Helper()
	pending, err := b.client.Raw().XPending(b.t.Context(),
		b.client.Key("stream", gateway.TelemetryStream), activation.TelemetryGroup).Result()
	if err != nil {
		return -1 // The worker has not made its group yet.
	}
	return pending.Count
}

const (
	soon  = 3 * time.Second
	again = 10 * time.Millisecond
)

func TestASlowFlightDoesNotHoldUpTheOthers(t *testing.T) {
	b := newBusy(t, "slow", "two", "three")
	b.flights.flightID, b.flights.slow = "slow", make(chan struct{})
	for _, id := range []string{"slow", "two", "three"} {
		b.report(id)
	}
	b.start(time.Minute)

	require.Eventually(t, func() bool { return len(b.shown()) == 2 }, soon, again)
	assert.ElementsMatch(t, []string{"two", "three"}, b.shown())

	close(b.flights.slow)
	assert.Eventually(t, func() bool { return len(b.shown()) == 3 && b.pending() == 0 }, soon, again)
}

// The worker carries on without it, and its report is claimed again.
func TestAFlightThatCannotBeCarriedIsTriedAgainWithoutStoppingTheOthers(t *testing.T) {
	b := newBusy(t, "lost", "two")
	b.flights.flightID = "lost"
	b.flights.failing.Store(true)
	b.report("lost")
	b.report("two")
	b.start(50 * time.Millisecond)

	require.Eventually(t, func() bool { return len(b.shown()) == 1 && b.pending() == 1 }, soon, again)
	assert.Equal(t, []string{"two"}, b.shown())

	b.flights.failing.Store(false)
	assert.Eventually(t, func() bool { return len(b.shown()) == 2 && b.pending() == 0 }, soon, again)
}

// A console told to stop does not wait for a flight it cannot carry, and leaves
// its report for the next one.
func TestAReportBeingCarriedWhenAConsoleStopsIsLeftForAnother(t *testing.T) {
	b := newBusy(t, "slow")
	b.flights.flightID, b.flights.slow = "slow", make(chan struct{})
	b.report("slow")
	stop := b.start(time.Minute)
	require.Eventually(t, func() bool { return b.pending() == 1 }, soon, again)
	stop()
	assert.Empty(t, b.shown())
	assert.Equal(t, int64(1), b.pending())

	close(b.flights.slow)
	b.start(10 * time.Millisecond)
	assert.Eventually(t, func() bool { return len(b.shown()) == 1 && b.pending() == 0 }, soon, again)
}

func TestOneFlightsReportsAreNeverCarriedTwoAtOnce(t *testing.T) {
	b := newBusy(t, "slow", "two")
	b.flights.flightID, b.flights.slow = "slow", make(chan struct{})
	for i := range 5 {
		b.reportAt("slow", flying.Add(time.Duration(i)*2*time.Second))
	}
	b.report("two")
	b.start(time.Minute)

	require.Eventually(t, func() bool { return len(b.shown()) == 1 }, soon, again, "the reports behind it were read")
	close(b.flights.slow)
	require.Eventually(t, func() bool { return b.pending() == 0 }, soon, again)
	assert.False(t, b.flights.twice.Load())
}

// counted is pictures that count how often one is read.
type counted struct {
	pictures
	reads int
}

func (c *counted) Picture(ctx context.Context, facility string) (surveillance.Picture, bool, error) {
	c.reads++
	return c.pictures.Picture(ctx, facility)
}

func TestTheTrafficIsReadOnceForEveryRole(t *testing.T) {
	seen, noted, out := &counted{pictures: pictures{}}, newInterest(), newStreams()
	known := flights{"flight-a": {ID: "flight-a", AirportID: "CYOW", ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true}}}
	worker, err := activation.NewWorker(known, &stations{published: map[contract.Role]contract.StationView{
		contract.RoleGround: {ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel},
		contract.RoleTower:  {ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower, FrequencyHz: towerChannel},
	}}, seen, newTimers(), noted, out, activation.WorkerConfig{Consumer: "console-a"}, quiet())
	require.NoError(t, err)
	require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "", ""))
	require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleTower, "", ""))

	require.NoError(t, worker.Reported(t.Context(), telemetry(flying)))

	assert.Len(t, out.inputs(t, contract.RoleGround), 1)
	assert.Len(t, out.inputs(t, contract.RoleTower), 1)
	assert.Equal(t, 1, seen.reads)
}

// A console that cannot show every window says how many it passed over, and not
// for every report.
func TestAConsoleThatIsBehindSaysSo(t *testing.T) {
	var said bytes.Buffer
	var ahead atomic.Int64
	b := newBusy(t, "flight-a")
	for i := range 5 {
		b.reportAt("flight-a", flying.Add(time.Duration(i-4)*2*time.Second))
	}
	worker, err := activation.NewWorker(b.flights, &grounds{}, pictures{}, newTimers(), b.noted, b.streams,
		activation.WorkerConfig{
			Consumer: "console-a", ReadBlock: 20 * time.Millisecond,
			Now: func() time.Time { return flying.Add(time.Second + time.Duration(ahead.Load())) },
		}, slog.New(slog.NewTextHandler(&said, nil)))
	require.NoError(t, err)
	run, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- worker.Run(run) }()
	carried := func() bool {
		groups, err := b.client.Raw().XInfoGroups(t.Context(), b.client.Key("stream", gateway.TelemetryStream)).Result()
		return err == nil && len(groups) == 1 && groups[0].Pending == 0 && groups[0].Lag == 0
	}
	require.Eventually(t, carried, soon, again)
	ahead.Store(int64(10 * time.Second))
	b.report("flight-a")
	require.Eventually(t, carried, soon, again)
	stop()
	require.NoError(t, <-done)

	// The first line is of what had been passed over when it was written, and
	// anything since waits for the next.
	windows := 0
	lines := regexp.MustCompile(`passed over.* reports=(\d+)`).FindAllStringSubmatch(said.String(), -1)
	for _, line := range lines {
		n, err := strconv.Atoi(line[1])
		require.NoError(t, err)
		windows += n
	}
	assert.LessOrEqual(t, len(lines), 2, said.String())
	assert.Equal(t, 4, windows, said.String())
	assert.Contains(t, said.String(), "oldest_ms=9000")
}

// trailing is a flight whose record takes a report in only after it has been
// read a number of times.
type trailing struct {
	flights
	before, after flight.Record
	until, reads  int
}

func (f *trailing) Get(context.Context, string) (flight.Record, bool, error) {
	f.reads++
	if f.reads > f.until {
		return f.after, true, nil
	}
	return f.before, true, nil
}

func TestAReportAheadOfItsRecordWaitsBrieflyForIt(t *testing.T) {
	reported := flying.Add(2*time.Second + 300*time.Microsecond)
	old := flight.Record{ID: "flight-a", AirportID: "CYOW", ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true}}
	moved := old
	// The record keeps milliseconds.
	moved.ObservedAt = reported.Truncate(time.Millisecond)
	moved.Ownship.LatitudeDeg = 45.33

	for name, test := range map[string]struct {
		until, reads int
		shows        flight.Record
	}{
		"already has it":          {until: 0, reads: 1, shows: moved},
		"has it a moment later":   {until: 1, reads: 2, shows: moved},
		"has it at the last look": {until: 2, reads: 3, shows: moved},
		"does not get it":         {until: 99, reads: 3, shows: old},
	} {
		t.Run(name, func(t *testing.T) {
			known, noted, out := &trailing{before: old, after: moved, until: test.until}, newInterest(), newStreams()
			worker, err := activation.NewWorker(known, &grounds{}, pictures{}, newTimers(), noted, out,
				activation.WorkerConfig{Consumer: "console-a"}, quiet())
			require.NoError(t, err)
			require.NoError(t, noted.Note(t.Context(), "flight-a", contract.RoleGround, "", ""))

			require.NoError(t, worker.Reported(t.Context(), telemetry(reported)))

			inputs := out.inputs(t, contract.RoleGround)
			require.Len(t, inputs, 1)
			assert.Equal(t, test.shows.Ownship.LatitudeDeg, inputs[0].World.Ownship.LatitudeDeg)
			assert.True(t, test.shows.ObservedAt.Equal(inputs[0].OccurredAt), "it is dated by what it shows")
			assert.Equal(t, test.reads, known.reads)
		})
	}
}
