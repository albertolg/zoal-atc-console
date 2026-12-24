package transmission_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

const groundChannelMHz = 121.8

// facility assembles the same components cmd/console does, over one Redis, so
// the path a pilot's words actually take is the path under test. Nothing is
// stubbed between them: every hop is a real consumer group.
type facility struct {
	t        *testing.T
	streams  *redisstore.Streams
	flights  *flight.Flights
	pictures *redisstore.SurveillancePictureStore
	host     *atcruntime.Host
	record   *redisstore.ConversationStore
	url      string
	// words are what every aircraft dialled here transcribes its turns as.
	words string

	stopController context.CancelFunc
}

func newFacility(t *testing.T, transcript string) *facility {
	t.Helper()
	ctx := t.Context()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	shared, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })

	streams := redisstore.NewStreams(shared)
	ownership, err := redisstore.NewOwnershipStore(shared, "console-a", 0)
	require.NoError(t, err)
	flightStore := redisstore.NewFlightStore(shared, 0)
	flights := flight.New(flightStore, ownership, flight.FlightsConfig{})

	// The aircraft leg.
	turns, err := turn.NewOpenTurns(redisstore.NewTurnOrderStore(shared))
	require.NoError(t, err)
	air, err := gateway.NewServer(ownership, turns, streams,
		gateway.Config{Console: "console-a", TelemetryInterval: time.Nanosecond}, quiet)
	require.NoError(t, err)
	server := httptest.NewServer(web.New(web.Router{Aircraft: air}, quiet))
	t.Cleanup(server.Close)

	// Presence and frequency membership.
	projector, err := flight.NewProjector(flightStore, streams,
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond}, quiet)
	require.NoError(t, err)
	go func() { _ = projector.Run(ctx) }()

	// The world picture, from the same position reports.
	pictures := redisstore.NewSurveillancePictureStore(shared, 0)
	fusion, err := surveillance.NewWorker(redisstore.NewSurveillanceReportStore(shared), pictures, streams,
		surveillance.WorkerConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond}, quiet)
	require.NoError(t, err)
	go func() { _ = fusion.Run(ctx) }()

	// Transcription happens in the cockpit: the test aircraft sends these words
	// in a transcript frame, as a plugin with local_stt does, and everything
	// downstream of them is real.

	// Assignment. The position is not declared anywhere: it exists because the
	// navdata dataset says this airport publishes that frequency for Ground.
	directory, err := routing.NewDirectory(&publishedGround{}, routing.DirectoryConfig{})
	require.NoError(t, err)
	routingWorker, err := routing.NewWorker(directory, redisstore.NewSequencerStore(shared), flights, pictures, streams,
		routing.WorkerConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond}, quiet)
	require.NoError(t, err)
	go func() { _ = routingWorker.Run(ctx) }()

	// The controller itself, unchanged, on the production runtime.
	language := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"radio_check","confidence":0.99,"slots":{}}`,
		}, nil
	})
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: language}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(shared), atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	// And the way back to the radio.
	out, err := transmission.NewWorker(flights, redisstore.NewGenerationStore(shared),
		redisstore.NewTransmissionLedgerStore(shared, 0), streams,
		transmission.WorkerConfig{
			Consumer: "test", Roles: []contract.Role{contract.RoleGround},
			ReadBlock: 50 * time.Millisecond,
			Queries:   redisstore.NewAircraftQueryStore(shared),
		}, quiet)
	require.NoError(t, err)
	go func() { _ = out.Run(ctx) }()
	go func() { _ = out.FollowAcknowledgements(ctx) }()
	go func() { _ = out.FollowReadings(ctx) }()

	// The panel half of the same client, and the record it reads back.
	record := redisstore.NewConversationStore(shared, 0)
	panelWorker, err := panel.NewWorker(redisstore.NewTurnOrderStore(shared), streams, panel.WorkerConfig{
		Consumer: "test", ReadBlock: 50 * time.Millisecond,
		Conversation: record, Plans: redisstore.NewFlightPlanStore(shared, 0),
	}, quiet)
	require.NoError(t, err)
	go func() { _ = panelWorker.Run(ctx) }()

	scribe, err := conversation.NewWorker(record, streams,
		conversation.WorkerConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond}, quiet)
	require.NoError(t, err)
	go func() { _ = scribe.Run(ctx) }()

	f := &facility{
		t: t, streams: streams, flights: flights, pictures: pictures, host: host,
		record: record, words: transcript,
		url: "ws" + server.URL[len("http"):] + gateway.Path,
	}
	working, stop := context.WithCancel(ctx)
	f.stopController = stop
	f.controller(working, "test")
	return f
}

// kill ends the controller instance this facility started, the way a deploy or
// a lost machine would: without finishing what it was holding.
func (f *facility) kill() { f.stopController() }

// controller starts one controller worker under a lifetime of its own, so a
// test can end an instance mid-turn and let another take the work over.
func (f *facility) controller(ctx context.Context, consumer string) {
	f.t.Helper()
	worker, err := atcruntime.NewWorker(f.host, f.streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: consumer, RealPilots: true,
		ReadBlock: 50 * time.Millisecond, ClaimIdle: 100 * time.Millisecond,
	})
	require.NoError(f.t, err)
	go func() { _ = worker.Run(ctx) }()
}

// aircraft behaves the way the shipped client does, and reads continuously so a
// silence can be asserted without killing the connection.
type aircraft struct {
	t     *testing.T
	conn  *websocket.Conn
	heard chan wire.Frame
	words string
}

func (f *facility) dial() *aircraft {
	f.t.Helper()
	conn, _, err := websocket.Dial(f.t.Context(), f.url, nil)
	require.NoError(f.t, err)
	conn.SetReadLimit(gateway.ReadLimit)
	f.t.Cleanup(func() { _ = conn.CloseNow() })

	a := &aircraft{t: f.t, conn: conn, heard: make(chan wire.Frame, 8), words: f.words}
	go func() {
		defer close(a.heard)
		for {
			_, data, err := conn.Read(f.t.Context())
			if err != nil {
				return
			}
			frame, err := wire.DecodeToAircraft(data)
			if err != nil {
				return
			}
			a.heard <- frame
		}
	}()
	return a
}

func (a *aircraft) say(frame any) {
	a.t.Helper()
	encoded, err := wire.Encode(frame)
	require.NoError(a.t, err)
	require.NoError(a.t, a.conn.Write(a.t.Context(), websocket.MessageText, encoded))
}

func (a *aircraft) hear(within time.Duration) (wire.Frame, bool) {
	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case frame, ok := <-a.heard:
		return frame, ok
	case <-timer.C:
		return nil, false
	}
}

// hearRadio is hear, past the console's greeting.
//
// Every connection opens with one pushed frame so the client's panel bridge
// learns something is on the other end of the socket; a test asserting what
// reached the radio wants the transmission rather than the hello.
func (a *aircraft) hearRadio(within time.Duration) (wire.Frame, bool) {
	a.t.Helper()
	deadline := time.Now().Add(within)
	for {
		frame, spoke := a.hear(time.Until(deadline))
		if !spoke {
			return nil, false
		}
		if _, greeting := frame.(*wire.GUIEvent); greeting {
			continue
		}
		return frame, true
	}
}

// tunedTo is the position report the client sends, on the channel under test.
func tunedTo(mhz float64) wire.Telemetry {
	return wire.Telemetry{Type: wire.TypeTelemetry, SessionID: "s1", State: &wire.TelemetrySnapshot{
		LatitudeDeg: 37.6213, LongitudeDeg: -122.3790, AltitudeFtMSL: 13,
		COM1FreqMHz: mhz, ActiveCOM: 1, OnGround: true,
		AirportID: "KSFO", TrafficStatus: wire.TrafficKnownEmpty,
	}}
}

// transmit sends one complete push-to-talk turn, transcribed in the cockpit.
func (a *aircraft) transmit(sequence uint64) {
	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: sequence,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.Transcript{
		Type: wire.TypeTranscript, SessionID: "s1", Sequence: sequence, DurationMS: 1500,
		Confidence: 0.94, Model: "fixed", Text: a.words,
	})
}

// TestPilotIsHeardAndAnswered is the whole point of the console, end to end: a
// pilot keys up on a staffed frequency and hears the controller reply, with
// every hop between them crossing Redis.
func TestPilotIsHeardAndAnswered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "heard"})
	a.say(tunedTo(groundChannelMHz))
	// The projection has to see the radio before the reply can be addressed to
	// it, and it is a separate consumer of a separate stream.
	requireTunedTo(t, f, "heard", groundChannelMHz)

	a.transmit(1)

	frame, spoke := a.hearRadio(20 * time.Second)
	require.True(t, spoke, "the pilot was never answered")
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok, "expected an atc_reply, got %T", frame)
	// No callsign, because the shipped protocol carries none and nothing yet
	// derives one from what the pilot said. Ground's phraseology handles that
	// case on purpose, and the reply is still the controller's own words.
	assert.Contains(t, strings.ToLower(reply.Text), "you are readable")
	assert.True(t, reply.Speak)
	assert.NotZero(t, reply.Generation, "a zero generation suppresses the delivery ack entirely")

	// And the acknowledgement finds its way back to the controller that spoke,
	// so semantic state can commit on the pilot having heard it rather than on
	// the console having said it.
	a.say(wire.SpeakAck{
		Type: wire.TypeSpeakAck, SessionID: "s1", Generation: reply.Generation,
		OK: true, AckBasis: "playback_estimate", SpeechAPI: "test", SpeechAPICalled: true,
	})
	var delivered contract.Input
	require.True(t, awaitInput(t, f, contract.RoleGround, contract.InputDeliveryResult, &delivered))
	require.NotNil(t, delivered.Delivery)
	assert.True(t, delivered.Delivery.Delivered)
	// With the airport it was said at: Delivery posts the clearance strip on
	// this acknowledgement, and a strip without a facility is refused.
	assert.NotEmpty(t, delivered.Station.Facility, "the acknowledgement names the facility")
	// And with the pilot's language, read from the flight: the menu the
	// controller publishes on this acknowledgement — its readback button
	// above all — is said in it.
	assert.Equal(t, contract.LanguageEnglish, delivered.Flight.Language,
		"the acknowledgement carries the language the flight record holds")

	// And all of it is one turn. Six streams and, in a split deployment, six
	// processes; an operator asked about this call has one identifier to ask
	// with rather than a join across six logs.
	assertOneTurn(t, f)
}

// assertOneTurn follows the exchange that just happened through the diagnostic
// journal, keyed on the turn the pilot spoke.
func assertOneTurn(t *testing.T, f *facility) {
	t.Helper()
	records, err := f.streams.RecentFlow(t.Context(), 200)
	require.NoError(t, err)
	var spoken string
	for _, record := range records {
		// The turn the aircraft transcribed is where the chain starts: the
		// words arrive as one stt.completed carrying the turn's identity.
		if record.Event.Type == event.TypeTurnCompleted {
			spoken = record.Event.CorrelationID
		}
	}
	require.NotEmpty(t, spoken, "the pilot's turn is where a chain starts")

	traced, err := f.streams.TraceFlow(t.Context(), spoken, 0)
	require.NoError(t, err)
	crossed := map[event.Type]bool{}
	for _, record := range traced {
		crossed[record.Event.Type] = true
	}
	for _, want := range []event.Type{
		event.TypeTurnCompleted, event.TypeControllerInput,
		event.TypeControllerOutcome, event.TypePluginEgress,
	} {
		assert.True(t, crossed[want], "%s is not in the turn's trace", want)
	}
	// The readback included: the aircraft acknowledges by generation and knows
	// nothing about turns, so this is the hop most easily lost.
	inputs := 0
	for _, record := range traced {
		if record.Event.Type == event.TypeControllerInput {
			inputs++
		}
	}
	assert.GreaterOrEqual(t, inputs, 2,
		"what the pilot said and what they acknowledged are both this turn")
}

// TestPilotOnAnUnstaffedChannelIsNotAnswered is the other half of frequency
// gating. Pilots talk on UNICOM and to each other constantly, and a console
// that answers everything it can hear is a console talking over people.
func TestPilotOnAnUnstaffedChannelIsNotAnswered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "elsewhere"})
	a.say(tunedTo(122.8))
	requireTunedTo(t, f, "elsewhere", 122.8)

	a.transmit(1)

	_, spoke := a.hearRadio(3 * time.Second)
	assert.False(t, spoke, "the console answered a call on a frequency nobody is working")
}

// TestPilotWhoLeftTheFrequencyIsNotAnswered covers the gap transcription opens
// up. The words were said on Ground; by the time they were understood the pilot
// had gone. Transmitting anyway would leave the console believing it told them
// something they never heard.
func TestPilotWhoLeftTheFrequencyIsNotAnswered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")
	a := f.dial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "departed"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "departed", groundChannelMHz)

	a.transmit(1)
	// Retuning immediately, so the reply is decided for Ground and arrives at a
	// flight the projection now knows is somewhere else.
	a.say(tunedTo(118.85))
	requireTunedTo(t, f, "departed", 118.85)

	_, spoke := a.hearRadio(3 * time.Second)
	assert.False(t, spoke, "a reply reached a pilot who had already changed frequency")

	// And the controller is told, as it is when the aircraft could not play
	// one: into Minneapolis Approach waited for the readback of a clearance
	// that was never sent, and never handed the arrival to Tower.
	var result contract.Input
	require.True(t, awaitInput(t, f, contract.RoleGround, contract.InputDeliveryResult, &result),
		"the controller was never told its reply was not delivered")
	require.NotNil(t, result.Delivery)
	assert.False(t, result.Delivery.Delivered)
	assert.NotEmpty(t, result.Delivery.Reason)
}

func requireTunedTo(t *testing.T, f *facility, flightID string, mhz float64) {
	t.Helper()
	want := contract.FrequencyHz(mhz * 1_000_000)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		record, found, err := f.flights.Get(t.Context(), flightID)
		require.NoError(t, err)
		if found && record.ActiveFrequencyHz == want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the projection never saw %s on %.3f MHz", flightID, mhz)
}

func awaitInput(t *testing.T, f *facility, role contract.Role, kind contract.InputKind, out *contract.Input) bool {
	t.Helper()
	stream := atcruntime.ControllerPilotStream(role)
	group := "vertical-observer"
	require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, group))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		deliveries, err := f.streams.ReadNew(t.Context(), stream, group, "observer", 32, 200*time.Millisecond)
		require.NoError(t, err)
		for _, delivery := range deliveries {
			if delivery.Event.Type != event.TypeControllerInput {
				continue
			}
			var input contract.Input
			require.NoError(t, json.Unmarshal(delivery.Event.Payload, &input))
			if input.Kind == kind {
				*out = input
				return true
			}
		}
	}
	return false
}

// publishedGround is the one airport this vertical needs out of the dataset.
type publishedGround struct{}

func (*publishedGround) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	return navdata.IdentifyStations([]navdata.PublishedStation{{
		Airport: "KSFO", Role: contract.RoleGround,
		FrequencyHz: contract.FrequencyHz(groundChannelMHz * 1_000_000), Name: "GND",
	}}), nil
}
