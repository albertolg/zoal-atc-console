package transcription

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// flying is who is flying, as the flight projection answers it.
type flying struct {
	records []flight.Record
	err     error
}

func (f *flying) List(context.Context) ([]flight.Record, error) { return f.records, f.err }

func (f *flying) Get(_ context.Context, flightID string) (flight.Record, bool, error) {
	for _, record := range f.records {
		if record.ID == flightID {
			return record, true, f.err
		}
	}
	return flight.Record{}, false, f.err
}

// byChannel is a situation that names the station on the channel asked about.
type byChannel struct {
	stations map[contract.FrequencyHz]string
	unknown  string
}

func (b *byChannel) Situation(_ context.Context, flightID string, channel contract.FrequencyHz) (Situation, error) {
	if flightID == b.unknown {
		return Situation{}, errors.New("no plan store")
	}
	return Situation{Callsign: "ACA21", Station: b.stations[channel]}, nil
}

// refusing is an event stream that is down until it is mended.
type refusing struct {
	*redisstore.Streams
	down bool
}

func (r *refusing) Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error) {
	if r.down {
		return "", errors.New("redis down")
	}
	return r.Streams.Publish(ctx, stream, envelope)
}

// cockpit is one aircraft that transcribes for itself, on Ground.
func cockpit(id string) flight.Record {
	return flight.Record{ID: id, Connected: true, Epoch: 1, ActiveFrequencyHz: 121900000,
		Capabilities: []string{wire.CapabilityLocalSTT}}
}

type prompting struct {
	flights    *flying
	situations *byChannel
	stream     *refusing
	pusher     *Pusher
}

func newPrompting(t *testing.T, records ...flight.Record) *prompting {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	p := &prompting{
		flights: &flying{records: records},
		situations: &byChannel{stations: map[contract.FrequencyHz]string{
			121900000: "Toronto Ground", 118350000: "Toronto Tower"}},
		stream: &refusing{Streams: redisstore.NewStreams(client)},
	}
	p.pusher, err = NewPusher(p.flights, p.situations, p.stream,
		PusherConfig{Interval: time.Millisecond}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	return p
}

// sent is every prompt on its way to one aircraft, oldest first, and the
// connection each is for.
func (p *prompting) sent(t *testing.T, flightID string) (prompts []wire.STTContext, epochs []uint64) {
	t.Helper()
	entries, err := p.stream.Tail(t.Context(), gateway.EgressStream(flightID), 20)
	require.NoError(t, err)
	for _, entry := range entries {
		var out gateway.Egress
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &out))
		frame, err := wire.DecodeToAircraft(out.Frame)
		require.NoError(t, err)
		prompt, ok := frame.(*wire.STTContext)
		require.True(t, ok, "expected an stt_context, got %T", frame)
		prompts, epochs = append(prompts, *prompt), append(epochs, out.Epoch)
	}
	return prompts, epochs
}

// The prompt follows the radio: sent once, not again while it stands, and
// again when the pilot tunes the next controller.
func TestACockpitIsSentItsPromptWhenItChanges(t *testing.T) {
	p := newPrompting(t, cockpit("flight-1"))
	require.NoError(t, p.pusher.push(t.Context()))
	require.NoError(t, p.pusher.push(t.Context()))

	prompts, epochs := p.sent(t, "flight-1")
	require.Len(t, prompts, 1, "an unchanged prompt is not sent again")
	assert.Equal(t, "en", prompts[0].Language)
	assert.Contains(t, prompts[0].Prompt, "Toronto Ground, ACA21.")
	assert.Equal(t, []uint64{1}, epochs, "fenced to the connection it was written for")

	p.flights.records[0].ActiveFrequencyHz = 118350000
	require.NoError(t, p.pusher.push(t.Context()))
	prompts, _ = p.sent(t, "flight-1")
	require.Len(t, prompts, 2)
	assert.Contains(t, prompts[1].Prompt, "Toronto Tower, ACA21.")
	assert.NotContains(t, prompts[1].Prompt, "Toronto Ground")
}

// A reconnected client has forgotten its prompt, so the same one is sent to
// the new connection.
func TestAReconnectedCockpitIsSentItsPromptAgain(t *testing.T) {
	p := newPrompting(t, cockpit("flight-1"))
	require.NoError(t, p.pusher.push(t.Context()))
	p.flights.records[0].Epoch = 2
	require.NoError(t, p.pusher.push(t.Context()))

	prompts, epochs := p.sent(t, "flight-1")
	require.Len(t, prompts, 2)
	assert.Equal(t, prompts[0], prompts[1])
	assert.Equal(t, []uint64{1, 2}, epochs)
}

// Only a connected client that said it transcribes is sent a prompt, and one
// whose situation cannot be read costs the others nothing.
func TestAPromptGoesOnlyToACockpitThatTranscribes(t *testing.T) {
	gone, deaf := cockpit("flight-gone"), cockpit("flight-deaf")
	gone.Connected, deaf.Capabilities = false, nil
	p := newPrompting(t, gone, deaf, cockpit("flight-unknown"), cockpit("flight-1"))
	p.situations.unknown = "flight-unknown"
	require.NoError(t, p.pusher.push(t.Context()))

	for flightID, want := range map[string]int{"flight-gone": 0, "flight-deaf": 0, "flight-unknown": 0, "flight-1": 1} {
		prompts, _ := p.sent(t, flightID)
		assert.Len(t, prompts, want, flightID)
	}
}

// A prompt that could not be sent has not been sent: it goes on the next look.
func TestAPromptThatCouldNotBeSentIsTriedAgain(t *testing.T) {
	p := newPrompting(t, cockpit("flight-1"))
	p.stream.down = true
	require.Error(t, p.pusher.push(t.Context()))
	p.stream.down = false
	require.NoError(t, p.pusher.push(t.Context()))
	prompts, _ := p.sent(t, "flight-1")
	assert.Len(t, prompts, 1)
}

// Run keeps looking after a failure, and ends without an error when the
// console stops.
func TestThePusherOutlivesAFailure(t *testing.T) {
	p := newPrompting(t, cockpit("flight-1"))
	failing := &failsOnce{flying: p.flights}
	pusher, err := NewPusher(failing, p.situations, p.stream,
		PusherConfig{Interval: time.Millisecond}, slog.New(slog.DiscardHandler))
	require.NoError(t, err)

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- pusher.Run(ctx) }()
	require.Eventually(t, func() bool {
		entries, err := p.stream.Tail(t.Context(), gateway.EgressStream("flight-1"), 1)
		return err == nil && len(entries) == 1
	}, 10*time.Second, 5*time.Millisecond)
	stop()
	assert.NoError(t, <-ended)
}

// failsOnce cannot list the flights the first time it is asked.
type failsOnce struct {
	*flying
	asked bool
}

func (f *failsOnce) List(ctx context.Context) ([]flight.Record, error) {
	if !f.asked {
		f.asked = true
		return nil, errors.New("redis down")
	}
	return f.flying.List(ctx)
}

func TestAPusherNeedsWhatItReadsAndWrites(t *testing.T) {
	flights, situations, stream := &flying{}, &byChannel{}, &refusing{}
	for name, build := range map[string]func() (*Pusher, error){
		"flights":    func() (*Pusher, error) { return NewPusher(nil, situations, stream, PusherConfig{}, nil) },
		"situations": func() (*Pusher, error) { return NewPusher(flights, nil, stream, PusherConfig{}, nil) },
		"stream":     func() (*Pusher, error) { return NewPusher(flights, situations, nil, PusherConfig{}, nil) },
	} {
		_, err := build()
		assert.Error(t, err, name)
	}
	_, err := NewPusher(flights, situations, stream, PusherConfig{}, nil)
	assert.NoError(t, err, "a zero config is a working one")
}
