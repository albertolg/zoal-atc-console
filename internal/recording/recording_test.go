package recording_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/recording"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/test/flightreplay"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const flightID = "7a90cf648896d57d"

type plans struct{}

func (*plans) Get(context.Context, string) (flightplan.Plan, bool, error) {
	return flightplan.Plan{FlightID: flightID, Callsign: "AC21", Origin: "CYYZ", Destination: "CYUL",
		CruiseAltFt: 33000, AircraftICAO: "A319", Route: "DEDKI5 MIGLO"}, true, nil
}

func tick(t *testing.T, id string, at time.Time) event.Envelope {
	t.Helper()
	envelope, err := event.New(id, event.TypePluginTelemetry, at, map[string]any{
		"flight_id": flightID,
		"state": map[string]any{"com1_freq_mhz": 121.9, "latitude_deg": 43.68,
			"longitude_deg": -79.62, "on_ground": true},
	})
	require.NoError(t, err)
	envelope.FlightID = flightID
	return envelope
}

func said(t *testing.T, id string, at time.Time, text string) event.Envelope {
	t.Helper()
	envelope, err := event.New(id, event.TypeTurnCompleted, at, map[string]any{
		"flight_id": flightID, "transcript": map[string]any{"text": text},
	})
	require.NoError(t, err)
	envelope.FlightID = flightID
	return envelope
}

// recordUntilDrained runs the workers until the recording group has read and
// acknowledged everything on every stream it records, and stops them.
//
// It waits for that rather than for a fixed time: Redis checks a blocking
// read's timeout ten times a second, so a pass over all the streams takes far
// longer than the few milliseconds each is given.
func recordUntilDrained(t *testing.T, streams *redisstore.Streams, workers ...*recording.Worker) {
	t.Helper()
	run, cancel := context.WithCancel(t.Context())
	done := make(chan struct{}, len(workers))
	for _, worker := range workers {
		go func() {
			_ = worker.Run(run)
			done <- struct{}{}
		}()
	}
	names := make([]string, 0, len(recording.Recorded))
	for name := range recording.Recorded {
		names = append(names, name)
	}
	require.Eventually(t, func() bool {
		stats, err := streams.Stats(t.Context(), names...)
		if err != nil {
			return false
		}
		for _, stat := range stats {
			read := false
			for _, group := range stat.Groups {
				if group.Group == recording.ConsumerGroup {
					read = group.Lag == 0 && group.Pending == 0
				}
			}
			if !read {
				return false
			}
		}
		return true
	}, 20*time.Second, 50*time.Millisecond, "the recorders never caught up")
	cancel()
	for range workers {
		<-done
	}
}

// Two consoles record one flight between them, and "new flight" starts a new
// recording. Each half reads back as a flight the replay can put in.
func TestAFlightIsRecordedOneSessionPerNewFlight(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	streams := redisstore.NewStreams(client)
	sessions := redisstore.NewRecordingSessionStore(client, time.Hour)
	dir := t.TempDir()

	start := time.Date(2026, 9, 24, 20, 46, 40, 0, time.UTC)
	ended := start.Add(10 * time.Minute)
	publish := func(stream string, envelope event.Envelope) {
		_, err := streams.Publish(ctx, stream, envelope)
		require.NoError(t, err)
	}
	publish(gateway.TelemetryStream, tick(t, "t1", start))
	// Weather names its flight only inside the sending connection's identity.
	weather, err := event.New("w1", event.TypeWeatherReported, start, map[string]any{
		"identity": map[string]any{"flight_id": flightID}, "text": "METAR CYYZ 251400Z 33010KT",
	})
	require.NoError(t, err)
	publish(gateway.WeatherStream, weather)
	publish(turn.CompletedStream, said(t, "s1", start.Add(time.Second), "ready to copy"))
	publish(gateway.TelemetryStream, tick(t, "t2", start.Add(5*time.Minute)))
	stop, err := event.New("end-1", event.TypeFlightSessionEnded, ended,
		flight.SessionEnded{FlightID: flightID, Reason: "pilot_ended", At: ended})
	require.NoError(t, err)
	stop.FlightID = flightID
	publish(flight.SessionEndedStream, stop)
	publish(gateway.TelemetryStream, tick(t, "t3", ended.Add(time.Minute)))
	publish(turn.CompletedStream, said(t, "s2", ended.Add(2*time.Minute), "ready to taxi"))

	// Two consoles, one consumer group, one after the other: the second finds
	// the group where the first left it. Run side by side, whichever event is
	// read first names the session, so the directory name would vary.
	for _, consumer := range []string{"console-a", "console-b"} {
		worker, err := recording.NewWorker(sessions, &plans{}, streams,
			recording.WorkerConfig{Dir: dir, Consumer: consumer, BatchSize: 1, ReadBlock: 60 * time.Millisecond}, nil)
		require.NoError(t, err)
		recordUntilDrained(t, streams, worker)
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	require.Equal(t, []string{
		recording.Name(start, flightID), recording.Name(ended, flightID),
	}, names, "one recording per session, named for when it began")

	first, err := flightreplay.Load(filepath.Join(dir, names[0]))
	require.NoError(t, err)
	assert.Len(t, first.Transcripts, 1)
	assert.Len(t, first.Telemetry, 2)
	assert.Len(t, first.Weather, 1, "the weather is recorded with the flight")
	require.NotNil(t, first.Plan, "the filed plan is kept with the recording")
	assert.Equal(t, "AC21", first.Plan.Callsign)

	second, err := flightreplay.Load(filepath.Join(dir, names[1]))
	require.NoError(t, err)
	assert.Len(t, second.Transcripts, 1)
	assert.Len(t, second.Telemetry, 1)
}

// An aircraft the console flies follows the timetable, and recording it would
// push real pilots' recordings out of the ones kept.
func TestAnAircraftTheConsoleFliesIsNotRecorded(t *testing.T) {
	ctx := t.Context()
	client, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	streams := redisstore.NewStreams(client)
	sessions := redisstore.NewRecordingSessionStore(client, time.Hour)
	dir := t.TempDir()

	start := time.Date(2026, 11, 26, 23, 53, 24, 0, time.UTC)
	for i, id := range []string{flight.SimulatedPrefix + "tt:1122:1795737204", flight.SimulatedPrefix + "tt:3170:1795737204"} {
		envelope := tick(t, fmt.Sprintf("ai-%d", i), start)
		envelope.FlightID = id
		_, err := streams.Publish(ctx, gateway.TelemetryStream, envelope)
		require.NoError(t, err)
	}
	_, err = streams.Publish(ctx, gateway.TelemetryStream, tick(t, "real", start))
	require.NoError(t, err)

	worker, err := recording.NewWorker(sessions, &plans{}, streams,
		recording.WorkerConfig{Dir: dir, Keep: 1, Consumer: "console-a", BatchSize: 1, ReadBlock: 60 * time.Millisecond}, nil)
	require.NoError(t, err)
	recordUntilDrained(t, streams, worker)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the real pilot's flight")
	assert.Equal(t, recording.Name(start, flightID), entries[0].Name())
	pending, err := streams.ClaimStale(ctx, gateway.TelemetryStream, recording.ConsumerGroup, "probe", 0, 10)
	require.NoError(t, err)
	assert.Empty(t, pending, "the AI flights' events are acknowledged, not left pending")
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

// What is not recorded is passed over together. One call to Redis for each
// report of an aircraft the console flies left a busy field's recorder
// thousands of events behind.
func TestWhatIsNotRecordedIsPassedOverTogether(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := &acks{Streams: redisstore.NewStreams(client)}
	start := time.Date(2026, 12, 25, 21, 0, 0, 0, time.UTC)
	for i := range 300 {
		envelope := tick(t, fmt.Sprint("ai-", i), start)
		envelope.FlightID = flight.SimulatedPrefix + "tt:1122:1795737204"
		_, err := streams.Publish(t.Context(), gateway.TelemetryStream, envelope)
		require.NoError(t, err)
	}
	_, err = streams.Publish(t.Context(), gateway.TelemetryStream, tick(t, "real", start))
	require.NoError(t, err)
	dir := t.TempDir()
	worker, err := recording.NewWorker(redisstore.NewRecordingSessionStore(client, time.Hour), &plans{}, streams,
		recording.WorkerConfig{Dir: dir, Consumer: "console-a", ReadBlock: 60 * time.Millisecond}, nil)
	require.NoError(t, err)
	recordUntilDrained(t, streams.Streams, worker)
	assert.LessOrEqual(t, streams.calls.Load(), int32(4))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the pilot's own report is still recorded")
}
