package pipeline_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/pipeline"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const (
	groundMHz = 121.8
	groundHz  = contract.FrequencyHz(121_800_000)

	// answeredWithin is how long a turn has to cross the pipeline before the
	// test gives up on it.
	answeredWithin = 20 * time.Second
	lookEvery      = 20 * time.Millisecond
)

// flown is the moment the tests' clock starts at: long enough ago that a
// component reading the wall clock instead takes every report for an old one.
var flown = time.Date(2026, time.January, 2, 15, 0, 0, 0, time.UTC)

// publishedGround is a dataset of one field with one position.
type publishedGround struct{}

func (*publishedGround) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	return navdata.IdentifyStations([]navdata.PublishedStation{{
		Airport: "KSFO", Role: contract.RoleGround, FrequencyHz: groundHz, Name: "GND",
	}}), nil
}

// ended is one component that returned, and with what.
type ended struct {
	name string
	err  error
}

// console is one running pipeline.
type console struct {
	*pipeline.Pipeline
	shared *redisstore.Client
	stop   context.CancelFunc
	ended  chan ended

	mutex   sync.Mutex
	started []string
}

// run is the supervisor a pipeline is given: it starts a component and keeps
// what it returned.
func (c *console) run(ctx context.Context) func(string, func(context.Context) error) {
	return func(name string, component func(context.Context) error) {
		c.mutex.Lock()
		c.started = append(c.started, name)
		c.mutex.Unlock()
		go func() { c.ended <- ended{name: name, err: component(ctx)} }()
	}
}

// returned waits for every component started to have returned, and is what each
// one returned with.
func (c *console) returned(t *testing.T) map[string]error {
	t.Helper()
	c.mutex.Lock()
	want := append([]string(nil), c.started...)
	c.mutex.Unlock()
	require.NotEmpty(t, want)
	out := map[string]error{}
	timeout := time.After(answeredWithin)
	for len(out) < len(want) {
		select {
		case one := <-c.ended:
			out[one.name] = one.err
		case <-timeout:
			t.Fatalf("components still running: started %v, returned %v", want, out)
		}
	}
	return out
}

// facility is the shared state consoles run against, and the test's hold on it.
type facility struct {
	t       *testing.T
	prefix  string
	shared  *redisstore.Client
	streams *redisstore.Streams
	// elapsed is how far the facility's clock has moved from flown.
	elapsed atomic.Int64
}

func newFacility(t *testing.T) *facility {
	t.Helper()
	f := &facility{t: t, prefix: redistest.Prefix(t)}
	f.shared = f.open()
	f.streams = redisstore.NewStreams(f.shared)
	return f
}

func (f *facility) open() *redisstore.Client {
	f.t.Helper()
	shared, err := redisstore.Open(f.t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: f.prefix})
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = shared.Close() })
	return shared
}

func (f *facility) now() time.Time { return flown.Add(time.Duration(f.elapsed.Load())) }

// config is a console of this facility, on a connection of its own.
func (f *facility) config(consumer string) pipeline.Config {
	f.t.Helper()
	shared := f.open()
	ownership, err := redisstore.NewOwnershipStore(shared, consumer, 0)
	require.NoError(f.t, err)
	directory, err := routing.NewDirectory(&publishedGround{}, routing.DirectoryConfig{})
	require.NoError(f.t, err)
	return pipeline.Config{
		Shared: shared, Streams: redisstore.NewStreams(shared), Directory: directory,
		Flights: flight.New(redisstore.NewFlightStore(shared, 0), ownership, flight.FlightsConfig{}),
		Dependencies: roles.Dependencies{Model: contract.LanguageModelFunc(
			func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
				return contract.ModelResponse{RequestID: request.ID,
					Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
			})},
		Consumer: consumer, Pace: event.Pace{ReadBlock: 20 * time.Millisecond},
		TimerTick: 20 * time.Millisecond, Now: f.now,
	}
}

// start runs a console until the test ends or it is stopped.
func (f *facility) start(cfg pipeline.Config) *console {
	f.t.Helper()
	ctx, stop := context.WithCancel(f.t.Context())
	f.t.Cleanup(stop)
	running := &console{shared: cfg.Shared, stop: stop, ended: make(chan ended, 64)}
	cfg.Run = running.run(ctx)
	started, err := pipeline.Start(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(f.t, err)
	running.Pipeline = started
	return running
}

func (f *facility) publish(stream string, envelope event.Envelope, err error) {
	f.t.Helper()
	require.NoError(f.t, err)
	_, err = f.streams.Publish(f.t.Context(), stream, envelope)
	require.NoError(f.t, err)
}

// board connects an aircraft standing at San Francisco on Ground's channel,
// and waits until the console knows it is there.
func (f *facility) board(flightID string) {
	f.t.Helper()
	ownership, err := redisstore.NewOwnershipStore(f.shared, "socket", time.Minute)
	require.NoError(f.t, err)
	lease, err := ownership.Claim(f.t.Context(), flightID)
	require.NoError(f.t, err)
	envelope, err := event.New(flightID+":telemetry", event.TypePluginTelemetry, f.now(), gateway.TelemetryReport{
		Identity:   gateway.Identity{FlightID: flightID, ConnectionID: "c1", Epoch: lease.Epoch, Console: "socket"},
		ObservedAt: f.now(),
		State: &wire.TelemetrySnapshot{
			LatitudeDeg: 37.6213, LongitudeDeg: -122.3790, AltitudeFtMSL: 13, OnGround: true,
			COM1FreqMHz: groundMHz, ActiveCOM: 1, AirportID: "KSFO", TrafficStatus: wire.TrafficKnownEmpty,
		},
	})
	f.publish(gateway.TelemetryStream, envelope, err)
	flights := flight.New(redisstore.NewFlightStore(f.shared, 0), ownership, flight.FlightsConfig{})
	require.Eventually(f.t, func() bool {
		record, found, err := flights.Get(f.t.Context(), flightID)
		return err == nil && found && record.ActiveFrequencyHz == groundHz
	}, answeredWithin, lookEvery, "the console never saw %s on the frequency", flightID)
}

// say puts one finished turn on the stream the gateway puts them on.
func (f *facility) say(flightID, turnID string, ordinal uint64) {
	f.t.Helper()
	envelope, err := turn.NewCompletedEnvelope(turn.Completed{
		TurnID: turnID, Source: turn.SourceAircraft, FlightID: flightID, Sequence: ordinal, Ordinal: ordinal,
		Radio: turn.RadioCapture{TransmitCOM: 1, FrequencyHz: groundHz, ObservedAt: f.now(), Certain: true},
		Transcript: turn.Transcript{
			Text: "San Francisco Ground, radio check", Confidence: 0.94, Provider: "cockpit", Model: "fixed",
		},
		CompletedAt: f.now(),
	})
	f.publish(turn.CompletedStream, envelope, err)
}

// replies is every transmission sent to an aircraft so far.
func (f *facility) replies(flightID string) []*wire.ATCReply {
	f.t.Helper()
	sent, err := f.streams.Tail(f.t.Context(), gateway.EgressStream(flightID), 100)
	require.NoError(f.t, err)
	var out []*wire.ATCReply
	for _, delivery := range sent {
		var egress gateway.Egress
		require.NoError(f.t, json.Unmarshal(delivery.Event.Payload, &egress))
		frame, err := wire.DecodeToAircraft(egress.Frame)
		require.NoError(f.t, err)
		if reply, ok := frame.(*wire.ATCReply); ok {
			out = append(out, reply)
		}
	}
	return out
}

func (f *facility) awaitReplies(flightID string, count int) []*wire.ATCReply {
	f.t.Helper()
	var heard []*wire.ATCReply
	require.Eventually(f.t, func() bool {
		heard = f.replies(flightID)
		return len(heard) >= count
	}, answeredWithin, lookEvery, "%s was not answered", flightID)
	return heard
}

func TestAPipelineMissingWhatItNeedsStartsNothing(t *testing.T) {
	t.Parallel()
	whole := newFacility(t).config("console-a")
	for name, without := range map[string]func(*pipeline.Config){
		"shared state": func(cfg *pipeline.Config) { cfg.Shared = nil },
		"streams":      func(cfg *pipeline.Config) { cfg.Streams = nil },
		"a directory":  func(cfg *pipeline.Config) { cfg.Directory = nil },
		"flights":      func(cfg *pipeline.Config) { cfg.Flights = nil },
		"a consumer":   func(cfg *pipeline.Config) { cfg.Consumer = " " },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cfg := whole
			cfg.Run = func(component string, _ func(context.Context) error) {
				t.Errorf("%s was started without %s", component, name)
			}
			without(&cfg)
			started, err := pipeline.Start(cfg, nil)
			require.Error(t, err)
			assert.Nil(t, started)
		})
	}
	t.Run("a way to run components", func(t *testing.T) {
		t.Parallel()
		_, err := pipeline.Start(whole, nil)
		assert.ErrorContains(t, err, "a way to run components")
	})
}

// A replayed flight happened hours or months ago. Every component that compares
// a time has to do it on the clock it was given, or the aircraft has coasted
// out of the picture and left the frequency before anybody answers it.
func TestACallIsAnsweredOnTheClockThePipelineWasGiven(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	cfg := f.config("replay")
	cfg.Positional = []contract.Role{contract.RoleGround}
	running := f.start(cfg)
	f.board("pilot")

	f.say("pilot", "turn-1", 1)
	reply := f.awaitReplies("pilot", 1)[0]
	assert.Contains(t, reply.Text, "ou are readable")
	assert.NotZero(t, reply.Generation)

	var pictures []surveillance.Picture
	require.Eventually(t, func() bool {
		var err error
		pictures, err = running.Pictures.Pictures(t.Context())
		return err == nil && len(pictures) > 0
	}, answeredWithin, lookEvery, "the aircraft is in no picture")
	for _, picture := range pictures {
		require.Len(t, picture.Tracks, 1)
		assert.Equal(t, "participant:pilot", picture.Tracks[0].ID)
		assert.True(t, picture.ObservedAt.Equal(flown), "observed at %s", picture.ObservedAt)
	}

	record := redisstore.NewConversationStore(f.shared, 0)
	var said []conversation.Entry
	require.Eventually(t, func() bool {
		var err error
		said, err = record.Read(t.Context(), "pilot", 0)
		return err == nil && len(said) == 2
	}, answeredWithin, lookEvery, "the exchange was not recorded")
	bySpeaker := map[string]conversation.Entry{}
	for _, line := range said {
		bySpeaker[line.Kind] = line
	}
	assert.Equal(t, "San Francisco Ground, radio check", bySpeaker[conversation.SpeakerPilot].Text)
	assert.Equal(t, reply.Text, bySpeaker[conversation.SpeakerATC].Text)
	assert.Equal(t, "turn-1", bySpeaker[conversation.SpeakerATC].TurnID, "the answer belongs to the turn it answers")

	positions, err := redisstore.NewControllerStateStore(f.shared).Positions(t.Context(), "pilot", contract.RoleGround)
	require.NoError(t, err)
	assert.Len(t, positions, 1, "a positional role remembers the flight at the position that worked it")
}

func TestAControllersDeadlineComesDueOnTheClockThePipelineWasGiven(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	f.start(f.config("replay"))
	f.board("pilot")
	f.say("pilot", "turn-1", 1)
	f.awaitReplies("pilot", 1)

	deadline := f.now().Add(time.Hour)
	require.NoError(t, redisstore.NewControllerTimerStore(f.shared).Schedule(t.Context(), activation.Timer{
		FlightID: "pilot", Role: contract.RoleGround, ID: "reminder", Kind: "test_reminder", Deadline: deadline,
	}))
	// A deadline of a flight nobody holds is about nothing and is dropped, so
	// the answer has to have given Ground the flight first.
	custody := redisstore.NewCustodyStore(f.shared)
	require.Eventually(t, func() bool {
		worked, err := custody.WorkedStations(t.Context(), "pilot")
		return err == nil && len(worked) > 0
	}, answeredWithin, lookEvery, "nobody holds the flight")
	// An hour passes for the facility and none for the wall clock.
	f.elapsed.Store(int64(time.Hour))

	var fired contract.Input
	require.Eventually(t, func() bool {
		inputs, err := f.streams.Tail(t.Context(), atcruntime.ControllerPilotStream(contract.RoleGround), 100)
		if err != nil {
			return false
		}
		for _, delivery := range inputs {
			var input contract.Input
			if json.Unmarshal(delivery.Event.Payload, &input) == nil && input.Kind == contract.InputTimerFired &&
				input.Timer.ID == "reminder" {
				fired = input
				return true
			}
		}
		return false
	}, answeredWithin, lookEvery, "the deadline never came due")
	assert.Equal(t, "test_reminder", fired.Timer.Kind)
	assert.True(t, fired.OccurredAt.Equal(deadline), "fired at %s, due at %s", fired.OccurredAt, deadline)
}

// Real pilots and the console's own aircraft are read by different workers, so
// a role missing one of them is silent to half of its traffic.
func TestEveryAircraftIsAnsweredWhoeverFliesIt(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	f.start(f.config("console-a"))
	simulated := flight.SimulatedPrefix + "UAL12"
	for _, flightID := range []string{"pilot", simulated} {
		f.board(flightID)
		f.say(flightID, "turn-"+flightID, 1)
	}
	assert.Contains(t, f.awaitReplies("pilot", 1)[0].Text, "ou are readable")
	assert.Contains(t, f.awaitReplies(simulated, 1)[0].Text, "ou are readable")
}

// Scaling out is running more consoles against one Redis, and a pilot must not
// hear one of them for each.
func TestTwoConsolesAnswerATurnOnce(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	for _, name := range []string{"console-a", "console-b"} {
		cfg := f.config(name)
		cfg.ConsumerPerRole, cfg.ControllerClaimIdle = true, time.Minute
		f.start(cfg)
	}
	f.board("pilot")
	const turns = 4
	for ordinal := uint64(1); ordinal <= turns; ordinal++ {
		f.say("pilot", "turn-"+string(rune('0'+ordinal)), ordinal)
		// Turns are answered in order, so a second answer to an earlier one is
		// counted by the time this one's arrives.
		assert.Len(t, f.awaitReplies("pilot", int(ordinal)), int(ordinal))
	}
	generations := map[uint64]bool{}
	for _, reply := range f.replies("pilot") {
		generations[reply.Generation] = true
	}
	assert.Len(t, generations, turns, "every answer is a transmission of its own")
}

func TestCancellingTheContextStopsEveryComponent(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	running := f.start(f.config("console-a"))
	f.board("pilot")
	f.say("pilot", "turn-1", 1)
	f.awaitReplies("pilot", 1)
	running.stop()
	for name, err := range running.returned(t) {
		assert.NoError(t, err, "%s took a shutdown for a failure", name)
	}
}

// The supervisor restarts what fails, and can only do that for a component that
// says so: one that swallows it leaves a console that looks healthy and is not.
func TestAComponentThatLosesItsStoreSaysSo(t *testing.T) {
	t.Parallel()
	f := newFacility(t)
	running := f.start(f.config("console-a"))
	f.board("pilot")
	require.NoError(t, running.shared.Close())
	for name, err := range running.returned(t) {
		assert.Error(t, err, "%s stopped without saying why", name)
	}
}
