package flight_test

import (
	"context"
	"io"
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
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// projecting runs the projection over real streams, as a console does.
func projecting(t *testing.T) (*redisstore.FlightStore, *redisstore.Streams) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	projected := redisstore.NewFlightStore(client, 0)
	streams := redisstore.NewStreams(client)
	projector, err := flight.NewProjector(projected, streams,
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() { _ = projector.Run(ctx) }()
	return projected, streams
}

func publish(t *testing.T, streams *redisstore.Streams, stream, id string, kind event.Type, payload any) {
	t.Helper()
	envelope, err := event.New(id, kind, time.Now().UTC(), payload)
	require.NoError(t, err)
	_, err = streams.Publish(t.Context(), stream, envelope)
	require.NoError(t, err)
}

// A turn transcribed in the cockpit, or typed, never had audio here, and is
// still a transmission the aircraft made: "has the pilot spoken since?" counts
// it. The capability the client declared is kept so the console offers it only
// what it can use.
func TestATurnWithNoAudioHereIsStillCounted(t *testing.T) {
	projected, streams := projecting(t)
	publish(t, streams, gateway.PresenceStream, "c1", event.TypePluginConnected, gateway.Connected{
		FlightID: "talker", InstallationID: "talker",
		Capabilities: []string{wire.CapabilityLocalSTT}, At: time.Now().UTC(),
	})
	publish(t, streams, turn.CompletedStream, "t1", event.TypeTurnCompleted, turn.Completed{
		TurnID: "turn-1", Source: turn.SourceAircraft, FlightID: "talker", Ordinal: 3,
		CompletedAt: time.Now().UTC(),
		Transcript:  turn.Transcript{Text: "radio check", Confidence: 0.9, Provider: "aircraft", Model: "m"},
	})

	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "talker")
		// Presence and transcripts are two streams with two consumers: the
		// turn can be counted before the connection's capabilities land.
		return err == nil && found && record.TurnsCaptured == 3 && record.Can(wire.CapabilityLocalSTT)
	}, 5*time.Second, 20*time.Millisecond)
}

// The language the pilot chose on the hello is kept with the flight, so every
// controller answering them knows which to speak, and a reconnect from a
// client that names none is English again.
func TestThePilotsLanguageIsKeptWithTheFlight(t *testing.T) {
	projected, streams := projecting(t)
	publish(t, streams, gateway.PresenceStream, "c1", event.TypePluginConnected, gateway.Connected{
		FlightID: "parisien", InstallationID: "parisien",
		Language: "fr-FR", At: time.Now().UTC(),
	})
	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "parisien")
		return err == nil && found && record.Language == contract.LanguageFrench
	}, 5*time.Second, 20*time.Millisecond)

	publish(t, streams, gateway.PresenceStream, "c2", event.TypePluginConnected, gateway.Connected{
		FlightID: "parisien", InstallationID: "parisien", At: time.Now().UTC(),
	})
	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "parisien")
		return err == nil && found && record.Language == contract.LanguageEnglish
	}, 5*time.Second, 20*time.Millisecond)
}

// Only a radio the cockpit read for certain is where a pilot keyed up. One
// inferred from telemetry is a guess, and kept as a fact it would send the
// next reply to a channel the pilot may never have been on.
func TestOnlyACertainRadioIsKeptAsWhereThePilotKeyedUp(t *testing.T) {
	projected, streams := projecting(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	publish(t, streams, turn.CompletedStream, "certain", event.TypeTurnCompleted, turn.Completed{
		FlightID: "talker", Ordinal: 1,
		Radio: turn.RadioCapture{FrequencyHz: groundChannel, ObservedAt: at, Certain: true},
	})
	publish(t, streams, turn.CompletedStream, "inferred", event.TypeTurnCompleted, turn.Completed{
		FlightID: "talker", Ordinal: 2,
		Radio: turn.RadioCapture{FrequencyHz: 118_600_000, ObservedAt: at.Add(time.Second)},
	})

	var record flight.Record
	require.Eventually(t, func() bool {
		var err error
		record, _, err = projected.Load(t.Context(), "talker")
		return err == nil && record.TurnsCaptured == 2
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, groundChannel, record.KeyedHz)
	assert.True(t, record.KeyedAt.Equal(at), "keyed at %v", record.KeyedAt)
}

// An aircraft that disconnected is recorded as gone when it said it went. The
// last connection's goodbye arriving after a new one was made is not the new
// one's.
func TestADisconnectionIsRecordedForItsOwnConnection(t *testing.T) {
	projected, streams := projecting(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	arrive := func(id string, epoch uint64) {
		publish(t, streams, gateway.PresenceStream, id, event.TypePluginConnected,
			gateway.Connected{FlightID: "flyer", InstallationID: id, Epoch: epoch, At: at})
	}
	leave := func(id string, epoch uint64, when time.Time) {
		publish(t, streams, gateway.PresenceStream, id, event.TypePluginDisconnected,
			gateway.Disconnected{FlightID: "flyer", Epoch: epoch, At: when})
	}
	loaded := func(ready func(flight.Record) bool) {
		require.Eventually(t, func() bool {
			record, found, err := projected.Load(t.Context(), "flyer")
			return err == nil && found && ready(record)
		}, 5*time.Second, 20*time.Millisecond)
	}

	arrive("first", 1)
	arrive("second", 2)
	leave("late-goodbye", 1, at.Add(time.Second))
	// Behind the goodbye on the same stream, so once it is seen the goodbye
	// has been too.
	publish(t, streams, gateway.PresenceStream, "marker", event.TypePluginConnected,
		gateway.Connected{FlightID: "marker", At: at})
	require.Eventually(t, func() bool {
		_, found, err := projected.Load(t.Context(), "marker")
		return err == nil && found
	}, 5*time.Second, 20*time.Millisecond)
	loaded(func(record flight.Record) bool { return record.DisconnectedAt.IsZero() })

	leave("goodbye", 2, at.Add(2*time.Second))
	loaded(func(record flight.Record) bool { return record.DisconnectedAt.Equal(at.Add(2 * time.Second)) })
}
