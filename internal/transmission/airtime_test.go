package transmission_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const (
	airtimeStation                      = "CYOW_GND"
	airtimeChannel contract.FrequencyHz = 121900000
	airtimeFlight                       = "flight-a"
)

// listening is one aircraft connected at Ottawa and tuned to the station under
// test.
type listening struct{ at time.Time }

func (l *listening) Get(context.Context, string) (flight.Record, bool, error) {
	return flight.Record{
		ID: airtimeFlight, Callsign: "TEST123", Connected: true, Epoch: 1,
		ActiveFrequencyHz: airtimeChannel, ObservedAt: l.at,
		Ownship: contract.AircraftState{LatitudeDeg: 45.320, LongitudeDeg: -75.665, OnGround: true},
	}, true, nil
}

// frequency is the transmission worker over real Redis with a station arbiter
// attached, plus the streams either side of it.
type frequency struct {
	t       *testing.T
	worker  *transmission.Worker
	streams *redisstore.Streams
	airtime *redisstore.AirtimeStore
	now     time.Time
}

// newFrequency is one arbitrated console on a frequency. Each with adds an
// optional port to the worker's config.
func newFrequency(t *testing.T, with ...func(*transmission.WorkerConfig)) *frequency {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	streams, airtime, worker := consoleNamed(t, "console-a", now, true, with...)
	return &frequency{t: t, streams: streams, now: now, airtime: airtime, worker: worker}
}

// consoleNamed builds one console of a facility of its own.
func consoleNamed(t *testing.T, name string, now time.Time, arbitrated bool, with ...func(*transmission.WorkerConfig)) (*redisstore.Streams, *redisstore.AirtimeStore, *transmission.Worker) {
	t.Helper()
	return consoleOn(t, sharedRedis(t), name, now, arbitrated, with...)
}

// sharedRedis is one facility's Redis, for consoles that share it.
func sharedRedis(t *testing.T) *redisstore.Client {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// consoleOn builds one console's half of a facility on client. Two of them on
// one client share Redis, which is the deployment the arbiter exists for.
func consoleOn(t *testing.T, client *redisstore.Client, name string, now time.Time, arbitrated bool, with ...func(*transmission.WorkerConfig)) (*redisstore.Streams, *redisstore.AirtimeStore, *transmission.Worker) {
	t.Helper()
	streams := redisstore.NewStreams(client)
	airtime := redisstore.NewAirtimeStore(client, 0)
	cfg := transmission.WorkerConfig{
		Consumer: name, Roles: []contract.Role{contract.RoleGround},
		Now: func() time.Time { return now },
	}
	if arbitrated {
		cfg.Arbiter = airtime
	}
	for _, edit := range with {
		edit(&cfg)
	}
	worker, err := transmission.NewWorker(
		&listening{at: now}, redisstore.NewGenerationStore(client),
		redisstore.NewTransmissionLedgerStore(client, 0), streams, cfg,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return streams, airtime, worker
}

// decide publishes one committed controller outcome and hands it to the worker
// exactly as the stream loop would.
func (f *frequency) decide(id string, category contract.TransmissionCategory, text string, at time.Time) {
	f.t.Helper()
	f.decideBy(id, category, text, at, false)
}

// decideBy is decide, sent by datalink where datalink is set.
func (f *frequency) decideBy(id string, category contract.TransmissionCategory, text string, at time.Time, datalink bool) {
	f.t.Helper()
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	envelope, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
		InputEventID: id + ":input", Role: contract.RoleGround,
		FlightID: airtimeFlight, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: id, Role: contract.RoleGround, StationID: airtimeStation,
			FrequencyHz: airtimeChannel, Category: category, Text: text, Datalink: datalink,
		}},
	})
	require.NoError(f.t, err)
	envelope.FlightID = airtimeFlight
	envelope.StationID = airtimeStation
	require.NoError(f.t, f.worker.Process(f.t.Context(), stream, event.Delivery{Event: envelope}))
}

// spoken is what actually reached the aircraft, in the order it reached it.
func (f *frequency) spoken() []string {
	f.t.Helper()
	stream := gateway.EgressStream(airtimeFlight)
	require.NoError(f.t, f.streams.EnsureGroup(f.t.Context(), stream, "airtime-test"))
	deliveries, err := f.streams.ReadNew(f.t.Context(), stream, "airtime-test", "reader", 32, 50*time.Millisecond)
	require.NoError(f.t, err)

	said := make([]string, 0, len(deliveries))
	for _, delivery := range deliveries {
		// The envelope carries the already-encoded frame, because nothing but
		// the encoder may build what goes to the aircraft.
		var egress gateway.Egress
		require.NoError(f.t, json.Unmarshal(delivery.Event.Payload, &egress))
		var reply wire.ATCReply
		require.NoError(f.t, json.Unmarshal(egress.Frame, &reply))
		said = append(said, reply.Text)
	}
	return said
}

// One console draining its own station says everything, once, in duty order.
func TestOneStationSaysEverythingItOwesInDutyOrder(t *testing.T) {
	f := newFrequency(t)

	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	f.decide("taxi-2", contract.CategoryInstruction, "TEST456, taxi via Bravo.", f.now.Add(time.Second))

	assert.Equal(t, []string{"TEST123, taxi via Alpha.", "TEST456, taxi via Bravo."}, f.spoken(),
		"ordinary work in the order the pilots called")
}

// The promise this whole arbiter exists for: an alert decided after two
// ordinary instructions were already waiting is still said first.
func TestASafetyAlertIsNotSaidBehindOrdinaryInstructions(t *testing.T) {
	f := newFrequency(t)

	// Another console has the microphone, so everything decided here goes into
	// the queue and stays there. This is the busy frequency the ordering rule
	// is about; with nobody competing, each transmission would simply go as it
	// was decided and prove nothing.
	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	f.decide("taxi-2", contract.CategoryInstruction, "TEST456, taxi via Bravo.", f.now.Add(time.Second))
	// Decided last, and the only one that cannot wait.
	f.decide("alert", contract.CategorySafetyAlert,
		"TEST789, stop, traffic on the runway.", f.now.Add(2*time.Second))
	assert.Empty(t, f.spoken(), "nothing is said over the console holding the frequency")

	// It puts the microphone down, and the next decision drains everything.
	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	f.decide("taxi-3", contract.CategoryInstruction, "TEST999, taxi via Charlie.", f.now.Add(3*time.Second))

	assert.Equal(t, []string{
		"TEST789, stop, traffic on the runway.",
		"TEST123, taxi via Alpha.",
		"TEST456, taxi via Bravo.",
		"TEST999, taxi via Charlie.",
	}, f.spoken(), "the alert first, then ordinary work in the order the pilots called")
}

// A worker with no arbiter is every console before this one: it says things as
// it decides them. Refusing to would make the arbiter mandatory by stealth.
func TestAWorkerWithNoArbiterStillSpeaks(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	streams, airtime, worker := consoleNamed(t, "console-a", now, false)
	f := &frequency{t: t, worker: worker, streams: streams, airtime: airtime, now: now}

	// Somebody else holds the station, and it makes no difference: a worker
	// with no arbiter is not taking part in one.
	held, err := airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", now)
	assert.Equal(t, []string{"TEST123, taxi via Alpha."}, f.spoken())
}

// The outcome stream delivers at least once. An outcome redelivered while it is
// still waiting its turn must not be said to the pilot twice.
func TestAnOutcomeRedeliveredWhileWaitingIsSaidOnce(t *testing.T) {
	f := newFrequency(t)

	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	require.Empty(t, f.spoken())

	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	f.decide("taxi-2", contract.CategoryInstruction, "TEST456, taxi via Bravo.", f.now.Add(time.Second))

	assert.Equal(t, []string{"TEST123, taxi via Alpha.", "TEST456, taxi via Bravo."}, f.spoken())
}

// One console runs a goroutine per role, and the airtime lease lets its holder
// take it again, so every goroutine of the console holding a station holds it.
// Three of them read the same front entry and a pilot heard "climb and maintain
// flight level three eight zero" three times. Within one console a station is
// drained by one goroutine at a time.
func TestOneConsoleSaysAQueuedTransmissionOnce(t *testing.T) {
	f := newFrequency(t)
	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	envelope, err := event.New("once", event.TypeControllerOutcome, f.now, atcruntime.OutcomeEvent{
		InputEventID: "once:input", Role: contract.RoleGround,
		FlightID: airtimeFlight, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: "once", Role: contract.RoleGround, StationID: airtimeStation,
			FrequencyHz: airtimeChannel, Category: contract.CategoryInstruction,
			Text: "TEST123, climb and maintain flight level three eight zero.",
		}},
	})
	require.NoError(t, err)
	envelope.FlightID = airtimeFlight
	envelope.StationID = airtimeStation

	start := make(chan struct{})
	done := make(chan error, 8)
	for range 8 {
		go func() {
			<-start
			done <- f.worker.Process(t.Context(), stream, event.Delivery{Event: envelope})
		}()
	}
	close(start)
	for range 8 {
		require.NoError(t, <-done)
	}
	assert.Len(t, f.spoken(), 1)
}

// aired is what the record of the conversation was told went on the air, in
// the order it went.
func (f *frequency) aired() []string {
	f.t.Helper()
	require.NoError(f.t, f.streams.EnsureGroup(f.t.Context(), transmission.AiredStream, "aired-test"))
	deliveries, err := f.streams.ReadNew(f.t.Context(), transmission.AiredStream, "aired-test", "reader", 32, 50*time.Millisecond)
	require.NoError(f.t, err)
	said := make([]string, 0, len(deliveries))
	for _, delivery := range deliveries {
		var outcome atcruntime.OutcomeEvent
		require.NoError(f.t, json.Unmarshal(delivery.Event.Payload, &outcome))
		said = append(said, outcome.Outcome.Transmission.Text)
	}
	return said
}

// A transmission waiting in line for its frequency has not been said. At
// Denver Ground the record followed the decisions, and a pilot's HUD showed
// words the radio would not say for three minutes.
func TestATransmissionIsAiredWhenItIsSentNotWhenItIsDecided(t *testing.T) {
	f := newFrequency(t)

	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)

	f.decide("taxi-1", contract.CategoryInstruction, "TEST123, taxi via Alpha.", f.now)
	assert.Empty(t, f.aired(), "decided and waiting is not said")

	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	f.decide("taxi-2", contract.CategoryInstruction, "TEST456, taxi via Bravo.", f.now.Add(time.Second))

	assert.Equal(t, []string{"TEST123, taxi via Alpha.", "TEST456, taxi via Bravo."}, f.aired(),
		"each is aired as it goes, in the order it went")
}

// A transmission put in line by a console that stopped before saying it is
// said by another console that never queued anything on that station. The
// line is acknowledged work, and only the console that queued it used to know
// to look: on a quiet frequency nobody ever did.
func TestATransmissionLeftInLineByAStoppedConsoleIsStillSaid(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	shared := sharedRedis(t)
	_, stoppedAirtime, _ := consoleOn(t, shared, "console-stopped", now, true)
	streams, _, survivor := consoleOn(t, shared, "console-survivor", now, true,
		func(cfg *transmission.WorkerConfig) { cfg.Sweep = 50 * time.Millisecond })

	envelope, err := event.New("stranded", event.TypeControllerOutcome, now, atcruntime.OutcomeEvent{
		InputEventID: "stranded:input", Role: contract.RoleGround,
		FlightID: airtimeFlight, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: "stranded", Role: contract.RoleGround, StationID: airtimeStation,
			FrequencyHz: airtimeChannel, Category: contract.CategoryInstruction,
			Text: "TEST123, taxi to runway two five via alfa.",
		}},
	})
	require.NoError(t, err)
	envelope.FlightID = airtimeFlight
	envelope.StationID = airtimeStation
	// What the stopped console did before it went: put it in line, and no more.
	require.NoError(t, stoppedAirtime.Wait(t.Context(), transmission.Waiting{
		ID: envelope.ID, Station: airtimeStation, Duty: transmission.DutyRoutine,
		QueuedAt: now, Decided: envelope,
	}))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = survivor.Run(ctx) }()

	f := &frequency{t: t, streams: streams, now: now}
	var said []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(said) == 0 {
		said = append(said, f.spoken()...)
	}
	assert.Equal(t, []string{"TEST123, taxi to runway two five via alfa."}, said)
}
