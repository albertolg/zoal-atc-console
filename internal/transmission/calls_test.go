package transmission_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

func called(t *testing.T, flightID, source, text string, channel contract.FrequencyHz, at time.Time) event.Delivery {
	t.Helper()
	completed := turn.Completed{TurnID: flightID + ":turn", Source: source, FlightID: flightID,
		Radio: turn.RadioCapture{FrequencyHz: channel}, CompletedAt: at, Transcript: turn.Transcript{Text: text}}
	if source == turn.SourceMenu {
		completed.Selection = "taxi_departure"
	}
	envelope, err := event.New(flightID+":turn", event.TypeTurnCompleted, at, completed)
	require.NoError(t, err)
	return event.Delivery{EntryID: "0-1", Event: envelope}
}

// An AI pilot's call is heard by the real pilots on its channel in a pilot's
// voice, acknowledged by nobody; not by another AI pilot, not by a pilot on
// another channel. A real pilot's call is heard only once an operator lets
// pilots hear each other, and a typed one never, because it was not on the air.
func TestPilotsHearTheCallsOnTheirChannel(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	const ground = contract.FrequencyHz(121900000)
	tuned := func(id string, channel contract.FrequencyHz) flight.Record {
		return flight.Record{ID: id, Connected: true, Epoch: 1, ActiveFrequencyHz: channel, ObservedAt: now,
			AirportID: "CYOW", Callsign: map[string]string{"ai:JZA450": "JZA450"}[id]}
	}
	heard := false
	settings := contract.SettingsFunc(func(_ context.Context, setting string, role contract.Role) (bool, error) {
		return setting == contract.SettingPilotsHearPilots && role == "" && heard, nil
	})
	calls, err := transmission.NewCalls(&aFrequency{records: []flight.Record{
		tuned("ai:JZA450", ground), tuned("ai:POE21", ground), tuned("real-a", ground), tuned("real-b", ground),
		tuned("real-elsewhere", 118800000),
	}}, streams, transmission.CallsConfig{Consumer: "test", Now: func() time.Time { return now },
		Settings: settings, Telephony: contract.TelephonyFunc(func(designator string) (string, bool) {
			return "JAZZ", designator == "JZA"
		})},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	for _, id := range []string{"ai:JZA450", "ai:POE21", "real-a", "real-b", "real-elsewhere"} {
		heardBy(t, streams, id)
	}

	require.NoError(t, calls.Process(t.Context(), called(t, "ai:JZA450", turn.SourceMenu,
		"Ottawa Ground, JZA450, request taxi.", ground, now)))
	for _, id := range []string{"real-a", "real-b"} {
		got := heardBy(t, streams, id)
		require.Len(t, got, 1, id)
		assert.Equal(t, wire.SpeakerPilot, got[0].Speaker)
		assert.Equal(t, uint64(0), got[0].Generation, "nobody acknowledges another aircraft's call")
		assert.Equal(t, uint64(ground), got[0].FrequencyHz)
		assert.Equal(t, "Ottawa Ground, Jazz four fifty, request taxi.", got[0].Text, "said as on the radio")
		assert.NotZero(t, got[0].Voice)
	}
	assert.Empty(t, heardBy(t, streams, "ai:POE21"), "an AI pilot was spoken to")
	assert.Empty(t, heardBy(t, streams, "ai:JZA450"), "the caller heard itself")
	assert.Empty(t, heardBy(t, streams, "real-elsewhere"), "heard on another channel")

	fromReal := called(t, "real-a", turn.SourceAircraft, "Ottawa Ground, Cessna one two three, ready to taxi.", ground, now)
	require.NoError(t, calls.Process(t.Context(), fromReal))
	assert.Empty(t, heardBy(t, streams, "real-b"), "a real pilot relayed with the setting off")
	heard = true
	require.NoError(t, calls.Process(t.Context(), called(t, "real-a", turn.SourceAircraft,
		"Ottawa Ground, Cessna one two three, ready to taxi.", ground, now.Add(time.Second))))
	assert.Len(t, heardBy(t, streams, "real-b"), 1, "the setting on, real pilots hear each other")
	assert.Empty(t, heardBy(t, streams, "ai:POE21"))

	require.NoError(t, calls.Process(t.Context(), called(t, "real-b", turn.SourceTyped, "ready to taxi", ground, now)))
	assert.Empty(t, heardBy(t, streams, "real-a"), "a typed call was spoken")
}

// An AI pilot speaks English with its operator's accent, not the field's: an
// Air France crew into Toronto is French, and a Jazz crew into Montreal is
// Canadian, which is American. A callsign naming no operator takes the
// field's (#1059).
func TestAPilotSpeaksWithItsOperatorsAccent(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	const tower = contract.FrequencyHz(118700000)
	at := func(id, callsign, field string) flight.Record {
		return flight.Record{ID: id, Connected: true, Epoch: 1, ActiveFrequencyHz: tower, ObservedAt: now,
			AirportID: field, Callsign: map[string]string{id: callsign}[id],
			Capabilities: []string{wire.CapabilityVoiceCatalogue}}
	}
	places := func(_ context.Context, field string) transmission.Place {
		if field == "CYUL" {
			return transmission.Place{Country: "CAN Canada", State: "Quebec"}
		}
		return transmission.Place{Country: "CAN Canada", State: "Ontario"}
	}
	calls, err := transmission.NewCalls(&aFrequency{records: []flight.Record{
		at("ai:AFR346", "AFR346", "CYYZ"), at("ai:JZA450", "JZA450", "CYUL"), at("ai:CGABC", "CGABC", "CYUL"),
		at("real", "ACA21", "CYYZ"),
	}}, streams, transmission.CallsConfig{Consumer: "test", Now: func() time.Time { return now },
		Places: places, Telephony: airline.Designators()},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	heardBy(t, streams, "real")

	for _, call := range []struct {
		flight string
		accent transmission.Accent
	}{
		{"ai:AFR346", transmission.AccentFrench},
		{"ai:JZA450", transmission.AccentAmerican},
		{"ai:CGABC", transmission.AccentFrench},
	} {
		require.NoError(t, calls.Process(t.Context(), called(t, call.flight, turn.SourceMenu, "Tower, ready.", tower, now)))
		got := heardBy(t, streams, "real")
		require.Len(t, got, 1, call.flight)
		assert.Contains(t, transmission.VoicesFor(call.accent), got[0].Voice, call.flight)
	}
}

// The relay follows the calls as they are made. A setting that cannot be read
// is a setting that is off, so no real pilot's voice goes out to others on the
// strength of a failure, and a call with no words or no channel is nobody's.
func TestTheRelayFollowsTheCallsAndKeepsPrivateWhatItIsNotSureOf(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	streams := redisstore.NewStreams(sharedRedis(t))
	const ground = contract.FrequencyHz(121900000)
	calls, err := transmission.NewCalls(&aFrequency{records: []flight.Record{
		tunedIn(now, "ai:JZA450", ground), tunedIn(now, "real-a", ground), tunedIn(now, "real-b", ground),
	}}, streams, transmission.CallsConfig{Consumer: "test", ReadBlock: 20 * time.Millisecond,
		Now: func() time.Time { return now },
		Settings: contract.SettingsFunc(func(context.Context, string, contract.Role) (bool, error) {
			return true, errDown
		})},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	announced, err := calls.Announce(t.Context(), "ai:JZA450", "blank", ground, "  ")
	require.NoError(t, err)
	assert.Zero(t, announced)
	announced, err = calls.Announce(t.Context(), "ai:JZA450", "nowhere", 0, "Ottawa Ground, request taxi")
	require.NoError(t, err)
	assert.Zero(t, announced)

	for _, call := range []event.Delivery{
		called(t, "real-a", turn.SourceAircraft, "Ottawa Ground, ready to taxi.", ground, now),
		called(t, "ai:JZA450", turn.SourceMenu, "Ottawa Ground, request pushback.", ground, now),
	} {
		_, err := streams.Publish(t.Context(), turn.CompletedStream, call.Event)
		require.NoError(t, err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- calls.Run(ctx) }()
	defer func() { stop(); require.NoError(t, <-done) }()

	var heard []wire.ATCReply
	require.Eventually(t, func() bool {
		heard = append(heard, heardBy(t, streams, "real-b")...)
		return len(heard) > 0
	}, 5*time.Second, 20*time.Millisecond)
	require.Len(t, heard, 1)
	assert.Equal(t, "Ottawa Ground, request pushback.", heard[0].Text, "the AI pilot's, and not the real one's before it")
}
