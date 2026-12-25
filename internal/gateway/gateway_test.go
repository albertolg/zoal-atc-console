package gateway_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/web"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// facility is one console instance with a live aircraft endpoint, over a real
// Redis: a fake would not reproduce the compare-and-set claim, consumer-group
// delivery and epoch fencing under test.
type facility struct {
	t       *testing.T
	streams *redisstore.Streams
	own     *redisstore.OwnershipStore
	server  *gateway.Server
	http    *httptest.Server
	url     string
}

func newFacility(t *testing.T, cfg gateway.Config) *facility {
	t.Helper()
	return newSecuredFacility(t, cfg, "")
}

// newSecuredFacility is a facility whose aircraft leg takes token, mounted
// through the console's own router so an upgrade crosses exactly the
// middleware a real one does.
func newSecuredFacility(t *testing.T, cfg gateway.Config, token string) *facility {
	t.Helper()
	ctx := t.Context()
	shared, err := redisstore.Open(ctx, redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	return newFacilityOn(t, shared, cfg, token)
}

// newFacilityOn is a console on shared state another facility may share: two
// consoles behind one load balancer.
func newFacilityOn(t *testing.T, shared *redisstore.Client, cfg gateway.Config, token string) *facility {
	t.Helper()
	if cfg.Console == "" {
		cfg.Console = "console-a"
	}
	streams := redisstore.NewStreams(shared)
	own, err := redisstore.NewOwnershipStore(shared, cfg.Console, 0)
	require.NoError(t, err)
	cfg.Handover = own
	turns, err := turn.NewOpenTurns(redisstore.NewTurnOrderStore(shared))
	require.NoError(t, err)

	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := gateway.NewServer(own, turns, streams, cfg, quiet)
	require.NoError(t, err)

	httpServer := httptest.NewServer(web.New(web.Router{Aircraft: server, AircraftToken: token}, quiet))
	t.Cleanup(httpServer.Close)

	return &facility{
		t: t, streams: streams, own: own, server: server, http: httpServer,
		url: "ws" + httpServer.URL[len("http"):] + gateway.Path,
	}
}

// aircraft is a client that behaves the way the shipped one does: text frames,
// no ping, no subprotocol, and it speaks first.
//
// It reads continuously in the background, because abandoning a read closes the
// whole connection, and some tests assert that the console says nothing.
type aircraft struct {
	t     *testing.T
	conn  *websocket.Conn
	heard chan wire.Frame
}

func (f *facility) dial(headers http.Header) (*aircraft, *http.Response) {
	f.t.Helper()
	conn, resp, err := websocket.Dial(f.t.Context(), f.url, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		return nil, resp
	}
	conn.SetReadLimit(gateway.ReadLimit)
	f.t.Cleanup(func() { _ = conn.CloseNow() })

	a := &aircraft{t: f.t, conn: conn, heard: make(chan wire.Frame, 16)}
	go a.listen(f.t.Context())
	return a, resp
}

func (a *aircraft) listen(ctx context.Context) {
	defer close(a.heard)
	for {
		_, data, err := a.conn.Read(ctx)
		if err != nil {
			return
		}
		frame, err := wire.DecodeToAircraft(data)
		if err != nil {
			return
		}
		select {
		case a.heard <- frame:
		case <-ctx.Done():
			return
		}
	}
}

func (f *facility) mustDial() *aircraft {
	f.t.Helper()
	a, resp := f.dial(nil)
	require.NotNil(f.t, a, "dial failed with %v", resp)
	return a
}

func (a *aircraft) say(frame any) {
	a.t.Helper()
	encoded, err := wire.Encode(frame)
	require.NoError(a.t, err)
	require.NoError(a.t, a.conn.Write(a.t.Context(), websocket.MessageText, encoded))
}

// hear takes one frame, or reports that the console said nothing in time.
func (a *aircraft) hear(within time.Duration) (wire.Frame, bool) {
	a.t.Helper()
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
// Every connection opens with one pushed frame for the client's panel bridge; a
// test asserting what reached the radio skips it.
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

// await reads the stream from its beginning until a payload of the wanted type
// decodes into out, or the deadline passes.
func await[T any](t *testing.T, streams *redisstore.Streams, stream string, wanted event.Type, out *T) bool {
	t.Helper()
	group := "test-observer"
	require.NoError(t, streams.EnsureGroup(t.Context(), stream, group))
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		deliveries, err := streams.ReadNew(t.Context(), stream, group, "observer", 32, 200*time.Millisecond)
		require.NoError(t, err)
		for _, delivery := range deliveries {
			if delivery.Event.Type != wanted {
				continue
			}
			require.NoError(t, json.Unmarshal(delivery.Event.Payload, out))
			return true
		}
	}
	return false
}

func TestAircraftIsClaimedAndHeard(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{Console: "console-a", TelemetryInterval: time.Nanosecond})
	a := f.mustDial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "7a90cf648896d57d"})
	a.say(wire.Telemetry{Type: wire.TypeTelemetry, SessionID: "s1", State: &wire.TelemetrySnapshot{
		LatitudeDeg: 37.62, LongitudeDeg: -122.38, AltitudeFtMSL: 13,
		COM1FreqMHz: 121.8, ActiveCOM: 1, OnGround: true, AirportID: "KSFO",
	}})

	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	assert.Equal(t, "7a90cf648896d57d", connected.FlightID)
	assert.Equal(t, "7a90cf648896d57d", connected.InstallationID)
	assert.Equal(t, "console-a", connected.Console)
	assert.Equal(t, 3, connected.Protocol)
	assert.False(t, connected.Anonymous)
	assert.NotZero(t, connected.Epoch)

	var report gateway.TelemetryReport
	require.True(t, await(t, f.streams, gateway.TelemetryStream, event.TypePluginTelemetry, &report))
	assert.Equal(t, "7a90cf648896d57d", report.FlightID)
	assert.Equal(t, "KSFO", report.State.AirportID)
	assert.InDelta(t, 37.62, report.State.LatitudeDeg, 1e-9)

	// The lease is what makes connectedness knowable from any instance, so it
	// must actually be held.
	console, epoch, held := f.own.Holder(t.Context(), "7a90cf648896d57d")
	assert.True(t, held)
	assert.Equal(t, "console-a", console)
	assert.Equal(t, connected.Epoch, epoch)
}

// Whoever reads a stream without knowing the payload, and Redis when it puts one
// flight's unfinished entries in order, know the flight from the envelope only.
func TestEveryEventFromAnAircraftNamesItsFlightOnTheEnvelope(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{TelemetryInterval: time.Nanosecond})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "named"})
	a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{AirportID: "KSFO"}})
	a.say(wire.TelemetryQueryResult{Type: wire.TypeTelemetryQueryResult, QueryID: 4})

	for _, stream := range []string{gateway.PresenceStream, gateway.TelemetryStream, gateway.ReadingStream} {
		require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, "envelopes"))
		var deliveries []event.Delivery
		require.Eventually(t, func() bool {
			var err error
			deliveries, err = f.streams.ReadNew(t.Context(), stream, "envelopes", "observer", 1, 200*time.Millisecond)
			return err == nil && len(deliveries) == 1
		}, 10*time.Second, time.Millisecond, stream)
		assert.Equal(t, "named", deliveries[0].Event.FlightID, stream)
	}
}

func TestNothingIsWrittenBeforeTheAircraftSpeaks(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()

	// The client discards whatever shares a TCP segment with the handshake
	// response, so an accepted socket must stay silent until the aircraft has
	// spoken.
	_, spoke := a.hear(300 * time.Millisecond)
	assert.False(t, spoke, "the console volunteered a frame before the aircraft said anything")

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "quiet-first"})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	envelope, err := gateway.NewEgressEnvelope("greeting", time.Now().UTC(), connected.FlightID, connected.Epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 1, Text: "radio check, loud and clear"})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), gateway.EgressStream(connected.FlightID), envelope)
	require.NoError(t, err)

	frame, spoke := a.hearRadio(10 * time.Second)
	require.True(t, spoke, "the console never delivered the reply")
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok)
	assert.Equal(t, "radio check, loud and clear", reply.Text)
}

func TestEgressIsFencedToTheLiveConnection(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "fenced"})

	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	// Work produced for a dropped connection must not be read out on the next
	// one. The stale entry is published first, so without the fence it would
	// arrive before the current one.
	stale, err := gateway.NewEgressEnvelope("stale", time.Now().UTC(), connected.FlightID, connected.Epoch+1,
		&wire.ATCReply{Type: wire.TypeATCReply, Generation: 1, Text: "cleared for takeoff"})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), gateway.EgressStream(connected.FlightID), stale)
	require.NoError(t, err)

	current, err := gateway.NewEgressEnvelope("current", time.Now().UTC(), connected.FlightID, connected.Epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Generation: 2, Text: "hold short runway one niner left"})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), gateway.EgressStream(connected.FlightID), current)
	require.NoError(t, err)

	frame, spoke := a.hearRadio(10 * time.Second)
	require.True(t, spoke)
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok)
	assert.Equal(t, "hold short runway one niner left", reply.Text,
		"a transmission fenced to another connection reached the pilot")

	_, spoke = a.hearRadio(300 * time.Millisecond)
	assert.False(t, spoke, "more than one transmission was delivered")
}

func TestUnfencedEgressIsDelivered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "unfenced"})

	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	// Epoch zero is work that is correct on whatever connection the aircraft
	// has next.
	envelope, err := gateway.NewEgressEnvelope("any-connection", time.Now().UTC(), connected.FlightID, 0,
		&wire.TelemetryControl{Type: wire.TypeTelemetryControl, Profile: "approach", IntervalSecs: 0.5})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), gateway.EgressStream(connected.FlightID), envelope)
	require.NoError(t, err)

	frame, spoke := a.hearRadio(10 * time.Second)
	require.True(t, spoke)
	command, ok := frame.(*wire.TelemetryControl)
	require.True(t, ok)
	assert.InDelta(t, 0.5, command.IntervalSecs, 1e-9)
}

func TestOneInstallationTwoSimsAreTwoFlights(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{ReconnectQuiet: 300 * time.Millisecond})

	// Two sims launched from one X-Plane directory share an installation ID.
	// Merging them would put two pilots' transmissions on one flight.
	first := f.mustDial()
	first.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "shared"})
	var opened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	assert.Equal(t, "shared", opened.FlightID)

	// The first sim is flying, and a flying sim reports at 1Hz or faster.
	first.report(t.Context(), 50*time.Millisecond)

	second := f.mustDial()
	second.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "shared"})

	// The observer group is per test name, so the second connection is the next
	// presence event after the first.
	var also gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &also))
	assert.Equal(t, "shared#2", also.FlightID)
	assert.Equal(t, "shared", also.InstallationID)
}

func TestAircraftWithoutAHelloIsStillItsOwnFlight(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{TelemetryInterval: time.Nanosecond})

	// A client with no configured installation ID sends no hello at all, so the
	// first frame of a connection may be telemetry.
	a := f.mustDial()
	a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{AirportID: "KOAK"}})

	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	assert.True(t, connected.Anonymous)
	assert.Empty(t, connected.InstallationID)
	assert.NotEmpty(t, connected.FlightID)
}

// An audio_start without the radio it keyed takes the transmit radio from the
// freshest telemetry and says it is inferred.
func TestAnUnkeyedTurnInfersItsRadio(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{TelemetryInterval: time.Nanosecond})
	a := f.mustDial()

	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "talker"})
	a.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{
		COM1FreqMHz: 118.85, COM2FreqMHz: 121.9, ActiveCOM: 2,
	}})
	var report gateway.TelemetryReport
	require.True(t, await(t, f.streams, gateway.TelemetryStream, event.TypePluginTelemetry, &report))

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 4,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 4,
		DurationMS: 900, Model: "m", Text: "Ground, Delta one forty-one, request taxi"})

	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.Equal(t, uint64(1), completed.Ordinal, "the first turn of a flight is ordinal one")
	assert.False(t, completed.Radio.Certain)
	assert.Equal(t, 2, completed.Radio.TransmitCOM)
	assert.Equal(t, uint64(121_900_000), uint64(completed.Radio.FrequencyHz))
}

// A plugin that predates cockpit transcription uploads its recording. The turn
// is refused with the reason and takes no ordinal, so the pilot's next
// transmission is not held behind it.
func TestUploadedAudioIsRefused(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "old-plugin"})

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 1,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.AudioChunk{Type: wire.TypeAudioChunk, SessionID: "s1", Sequence: 1,
		PCM16Base64: base64.StdEncoding.EncodeToString(make([]byte, 320))})
	a.say(wire.AudioEnd{Type: wire.TypeAudioEnd, SessionID: "s1", Sequence: 1, DurationMS: 10})

	var refused turn.DeadLetter
	require.True(t, await(t, f.streams, turn.DeadLetterStream, event.TypeDeadLetter, &refused))
	assert.Equal(t, "old-plugin", refused.FlightID)
	assert.Zero(t, refused.Ordinal, "a refused turn takes no place in the order")
	assert.Contains(t, refused.Reason, "does not transcribe")

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 2,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 2,
		DurationMS: 900, Model: "m", Text: "roger"})
	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.Equal(t, uint64(1), completed.Ordinal, "the next turn is the first")
}

// A cancelled turn is never transcribed and takes no ordinal.
func TestCancelledTurnIsNotTranscribed(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "keyed-briefly"})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 1,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.AudioCancel{Type: wire.TypeAudioCancel, SessionID: "s1", Sequence: 1})
	// A late transcript for the cancelled turn finds nothing to close.
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 1,
		DurationMS: 100, Model: "m", Text: "abandoned"})
	// A second, complete turn shows the stream was reachable, so the absence of
	// the cancelled one means something.
	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 2,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 2,
		DurationMS: 900, Model: "m", Text: "kept"})

	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.Equal(t, uint64(2), completed.Sequence, "the abandoned turn was published")
	assert.Equal(t, uint64(1), completed.Ordinal, "and took no ordinal")
}

func TestSpeakAckBecomesADeliveryResult(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "acker"})
	a.say(wire.SpeakAck{
		Type: wire.TypeSpeakAck, SessionID: "s1", Generation: 7, OK: true,
		AckBasis: "playback_estimate", SpeechAPI: "macos", SpeechAPICalled: true,
		EstimatedDurationMS: 2400,
	})

	var result gateway.DeliveryResult
	require.True(t, await(t, f.streams, gateway.DeliveryStream, event.TypeDeliveryResult, &result))
	assert.Equal(t, "acker", result.FlightID)
	assert.Equal(t, uint64(7), result.Generation)
	assert.True(t, result.OK)
	assert.Equal(t, "playback_estimate", result.AckBasis)
}

// Something overheard that played in the cockpit comes back as a delivery
// result with generation zero, naming the hearing it answers. A generation-zero
// ack that names nothing is not published.
func TestAHeardAckNamesItsHearing(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "listener",
		Capabilities: []string{wire.CapabilityHeardAck}})
	a.say(wire.SpeakAck{Type: wire.TypeSpeakAck, OK: true})
	a.say(wire.SpeakAck{Type: wire.TypeSpeakAck, OK: true, HeardID: "tx-1", AckBasis: "synthesized_playback_elapsed"})

	var result gateway.DeliveryResult
	require.True(t, await(t, f.streams, gateway.DeliveryStream, event.TypeDeliveryResult, &result))
	assert.Equal(t, "listener", result.FlightID)
	assert.Zero(t, result.Generation)
	assert.Equal(t, "tx-1", result.HeardID, "the empty one was never published")
}

// report sends telemetry the way a flying sim does, until the test ends.
func (a *aircraft) report(ctx context.Context, every time.Duration) {
	frame, err := wire.Encode(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{AirportID: "CYYZ"}})
	require.NoError(a.t, err)
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if a.conn.Write(ctx, websocket.MessageText, frame) != nil {
					return
				}
			}
		}
	}()
}

// A half-open connection behind the load balancer reads nothing and reports no
// error. A silent holder is the socket the aircraft left, and the reconnect is
// the same flight.
func TestAReconnectTakesItsFlightBackFromASilentSocket(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{ReconnectQuiet: 300 * time.Millisecond})

	dead := f.mustDial()
	dead.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "ac127"})
	var opened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	// Then nothing: the socket stays open and silent, as a half-open one does.

	again := f.mustDial()
	again.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "ac127"})

	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))
	assert.Equal(t, "ac127", gone.FlightID)
	assert.Equal(t, opened.Epoch, gone.Epoch, "the silent socket is the one let go")

	var reopened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &reopened))
	assert.Equal(t, "ac127", reopened.FlightID, "the reconnect is the same flight, not a second one")
	assert.Greater(t, reopened.Epoch, opened.Epoch)

	// And it is the reconnect that is served.
	_, greeted := again.hear(2 * time.Second)
	assert.True(t, greeted)
}

func TestDisconnectReleasesTheFlight(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "leaver"})

	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	require.NoError(t, a.conn.Close(websocket.StatusNormalClosure, ""))

	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))
	assert.Equal(t, "leaver", gone.FlightID)
	assert.Equal(t, connected.Epoch, gone.Epoch)

	// Released, not left to expire, so a reconnect is immediate. The disconnect
	// is published while this console still holds the lease, which keeps
	// presence for one flight ordered by its owner, so the release lands just
	// after the event.
	assert.Eventually(t, func() bool {
		_, _, held := f.own.Holder(t.Context(), "leaver")
		return !held
	}, 2*time.Second, 10*time.Millisecond)
}

func TestReconnectGetsAFreshEpoch(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})

	first := f.mustDial()
	first.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "returner"})
	var opened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	require.NoError(t, first.conn.Close(websocket.StatusNormalClosure, ""))

	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))

	second := f.mustDial()
	second.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "returner"})
	var reopened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &reopened))
	assert.Equal(t, "returner", reopened.FlightID)
	assert.Greater(t, reopened.Epoch, opened.Epoch)
}

func TestUpgradeNeedsTheConfiguredToken(t *testing.T) {
	t.Parallel()
	f := newSecuredFacility(t, gateway.Config{}, "s3cret")

	conn, resp := f.dial(nil)
	assert.Nil(t, conn)
	require.NotNil(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	headers := http.Header{}
	headers.Set("Authorization", "Bearer s3cret")
	authorized, resp := f.dial(headers)
	require.NotNil(t, authorized, "a correct token was refused: %v", resp)
}

func TestOversizedFrameIsRefusedBeforeItReachesTheSocket(t *testing.T) {
	t.Parallel()
	// The client closes its connection on a frame over its own limit, so the
	// frame is refused before it is published.
	_, err := gateway.NewEgressEnvelope("too-big", time.Now().UTC(), "any", 0,
		&wire.ATCReply{Type: wire.TypeATCReply, Generation: 1, Text: string(make([]byte, gateway.MaxFrameToAircraft+1))})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "over the client's")
}

// An aircraft can dial twice when its socket dies: the first redial flushes
// what it had queued and is abandoned, and the second is the live socket. A
// holder that falls silent for the quiet window is a socket the aircraft left,
// however recently it said something.
func TestTwoRedialsAtOnceAreStillOneFlight(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{ReconnectQuiet: 300 * time.Millisecond})

	dead := f.mustDial()
	dead.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "anz1551"})
	var opened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))

	flushed := f.mustDial()
	flushed.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "anz1551"})
	time.Sleep(150 * time.Millisecond)
	talking := f.mustDial()
	talking.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "anz1551"})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	talking.report(ctx, 50*time.Millisecond)

	// The first redial takes the flight, flushes what it queued, and is left.
	var took gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &took))
	require.Equal(t, "anz1551", took.FlightID)
	for range 3 {
		flushed.say(wire.Telemetry{Type: wire.TypeTelemetry, State: &wire.TelemetrySnapshot{AirportID: "YSSY"}})
	}

	// Either redial may claim the flight first. If the flushed one does, the
	// talking one takes it over once the flushed one has been quiet for its
	// windows. If the talking one does, it keeps it, and the flushed one gets a
	// flight of its own. The assertion is therefore where the flight ends up: a
	// frame sent to whoever holds it reaches the talking socket.
	deadline := time.Now().Add(6 * time.Second)
	for attempt := 0; ; attempt++ {
		require.True(t, time.Now().Before(deadline), "the aircraft's flight is the socket still talking")
		_, epoch, held := f.own.Holder(t.Context(), "anz1551")
		if !held {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		envelope, err := gateway.NewEgressEnvelope("to-the-pilot-"+strconv.Itoa(attempt), time.Now().UTC(),
			"anz1551", epoch, &wire.TelemetryControl{Type: wire.TypeTelemetryControl, Profile: "taxi", IntervalSecs: 1})
		require.NoError(t, err)
		_, err = f.streams.Publish(t.Context(), gateway.EgressStream("anz1551"), envelope)
		require.NoError(t, err)
		if heardControl(talking, 500*time.Millisecond) {
			return
		}
	}
}

// heardControl reports whether a telemetry control frame reaches the aircraft
// within the wait, past whatever else it is sent first.
func heardControl(a *aircraft, wait time.Duration) bool {
	until := time.Now().Add(wait)
	for {
		left := time.Until(until)
		if left <= 0 {
			return false
		}
		frame, spoke := a.hear(left)
		if !spoke {
			return false
		}
		if _, ok := frame.(*wire.TelemetryControl); ok {
			return true
		}
	}
}

// Of two silent sockets, a reconnect takes the one heard from last, which is
// the one the client has just lost.
func TestAReconnectTakesTheSocketItJustLost(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{ReconnectQuiet: 300 * time.Millisecond})

	older := f.mustDial()
	older.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "pair"})
	oldCtx, stopOld := context.WithCancel(t.Context())
	older.report(oldCtx, 50*time.Millisecond)
	var first gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &first))

	newer := f.mustDial()
	newer.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "pair"})
	newCtx, stopNew := context.WithCancel(t.Context())
	newer.report(newCtx, 50*time.Millisecond)
	var second gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &second))
	require.Equal(t, "pair#2", second.FlightID, "two sims flying are two flights")

	stopOld()
	time.Sleep(time.Second)
	stopNew()
	time.Sleep(400 * time.Millisecond)

	again := f.mustDial()
	again.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "pair"})
	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))
	assert.Equal(t, "pair#2", gone.FlightID, "the socket heard from last is the one let go")
	var reopened gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &reopened))
	assert.Equal(t, "pair#2", reopened.FlightID)
}

// A reply fenced to another connection is not said, and the controller that
// decided it is told so.
func TestAFencedReplyIsReportedUndelivered(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "fenced-report"})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	stale, err := gateway.NewEgressEnvelope("stale", time.Now().UTC(), connected.FlightID, connected.Epoch+1,
		&wire.ATCReply{Type: wire.TypeATCReply, Generation: 7, Text: "cleared for takeoff"})
	require.NoError(t, err)
	_, err = f.streams.Publish(t.Context(), gateway.EgressStream(connected.FlightID), stale)
	require.NoError(t, err)

	var result gateway.DeliveryResult
	require.True(t, await(t, f.streams, gateway.DeliveryStream, event.TypeDeliveryResult, &result))
	assert.Equal(t, connected.FlightID, result.FlightID)
	assert.Equal(t, uint64(7), result.Generation)
	assert.False(t, result.OK)
	assert.Equal(t, gateway.ConnectionReplaced, result.AckBasis)
}
