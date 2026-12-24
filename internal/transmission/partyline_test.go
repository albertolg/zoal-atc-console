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
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// aFrequency is several aircraft, each tuned where it is tuned.
type aFrequency struct{ records []flight.Record }

func (f *aFrequency) Get(_ context.Context, id string) (flight.Record, bool, error) {
	for _, record := range f.records {
		if record.ID == id {
			return record, true, nil
		}
	}
	return flight.Record{}, false, nil
}

func (f *aFrequency) List(context.Context) ([]flight.Record, error) { return f.records, nil }

// tunedIn is an aircraft connected and tuned to channel, its cockpit declaring
// capabilities.
func tunedIn(now time.Time, id string, channel contract.FrequencyHz, capabilities ...string) flight.Record {
	return flight.Record{ID: id, Connected: true, Epoch: 1, ActiveFrequencyHz: channel, ObservedAt: now,
		Capabilities: capabilities}
}

// heardBy is every reply that reached one aircraft.
func heardBy(t *testing.T, streams *redisstore.Streams, flightID string) []wire.ATCReply {
	t.Helper()
	stream := gateway.EgressStream(flightID)
	require.NoError(t, streams.EnsureGroup(t.Context(), stream, "party-test"))
	deliveries, err := streams.ReadNew(t.Context(), stream, "party-test", "reader", 32, 50*time.Millisecond)
	require.NoError(t, err)
	var out []wire.ATCReply
	for _, delivery := range deliveries {
		var egress gateway.Egress
		require.NoError(t, json.Unmarshal(delivery.Event.Payload, &egress))
		var reply wire.ATCReply
		require.NoError(t, json.Unmarshal(egress.Frame, &reply))
		out = append(out, reply)
	}
	return out
}

// Ground's answer to one aircraft is heard by the other aircraft on Ground, as
// it would be on a radio, and acknowledged only by the one it was for.
func TestATransmissionIsHeardByEveryAircraftOnTheFrequency(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	worker, err := transmission.NewWorker(
		&aFrequency{records: []flight.Record{
			tunedIn(now, airtimeFlight, airtimeChannel), tunedIn(now, "flight-b", airtimeChannel),
			tunedIn(now, "flight-c", 118700000),
		}},
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "party", Roles: []contract.Role{contract.RoleGround},
			Now: func() time.Time { return now }},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	f := &frequency{t: t, worker: worker, streams: streams, now: now}

	f.decide("taxi-1", contract.CategoryInstruction, "Delta one fourteen, taxi via Alpha.", now)

	addressed := heardBy(t, streams, airtimeFlight)
	require.Len(t, addressed, 1)
	assert.NotZero(t, addressed[0].Generation, "the addressee acknowledges")

	overheard := heardBy(t, streams, "flight-b")
	require.Len(t, overheard, 1)
	assert.Equal(t, "Delta one fourteen, taxi via Alpha.", overheard[0].Text)
	assert.True(t, overheard[0].Speak, "heard, not only shown")
	assert.Zero(t, overheard[0].Generation, "and not acknowledged: it was not for them")

	assert.Empty(t, heardBy(t, streams, "flight-c"), "another frequency hears nothing")
}

// One person works a position, so the pilot it is for and every pilot
// overhearing it hear the same voice.
func TestEveryoneOnTheFrequencyHearsTheSameVoice(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	worker, err := transmission.NewWorker(
		&aFrequency{records: []flight.Record{
			tunedIn(now, airtimeFlight, airtimeChannel), tunedIn(now, "flight-b", airtimeChannel),
		}},
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "voiced", Roles: []contract.Role{contract.RoleGround},
			Now:    func() time.Time { return now },
			Voices: redisstore.NewVoiceStore(client),
			Places: func(context.Context, string) transmission.Place {
				return transmission.Place{Country: "CAN Canada", State: "Ontario"}
			}},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	f := &frequency{t: t, worker: worker, streams: streams, now: now}

	f.decide("taxi-1", contract.CategoryInstruction, "Delta one fourteen, taxi via Alpha.", now)

	addressed := heardBy(t, streams, airtimeFlight)
	require.Len(t, addressed, 1)
	assert.Contains(t, transmission.VoicesFor(transmission.AccentAmerican), addressed[0].Voice,
		"a Canadian position has an American voice")
	overheard := heardBy(t, streams, "flight-b")
	require.Len(t, overheard, 1)
	assert.Equal(t, addressed[0].Voice, overheard[0].Voice)
	assert.Equal(t, uint64(airtimeChannel), addressed[0].FrequencyHz, "said on the station's channel")
	assert.Equal(t, addressed[0].FrequencyHz, overheard[0].FrequencyHz)
}

// A clearance sent by datalink reaches its aircraft to be shown, not said:
// nobody else on the frequency hears it, and it holds the channel for nobody.
func TestADatalinkClearanceIsShownNotSaid(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	occupancy := redisstore.NewOccupancyStore(client)
	worker, err := transmission.NewWorker(
		&aFrequency{records: []flight.Record{
			tunedIn(now, airtimeFlight, airtimeChannel), tunedIn(now, "flight-b", airtimeChannel),
		}},
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "pdc", Roles: []contract.Role{contract.RoleGround},
			Now: func() time.Time { return now }, Occupancy: occupancy},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	f := &frequency{t: t, worker: worker, streams: streams, now: now}

	f.decideBy("pdc-1", contract.CategoryInstruction, "Air Canada one two three, cleared to Toronto.", now, true)

	addressed := heardBy(t, streams, airtimeFlight)
	require.Len(t, addressed, 1)
	assert.False(t, addressed[0].Speak, "shown, not said")
	assert.NotZero(t, addressed[0].Generation, "and still acknowledged")
	assert.Empty(t, heardBy(t, streams, "flight-b"), "nobody else hears a datalink message")
	quiet, err := occupancy.QuietFrom(t.Context(), airtimeChannel, channel.Site{}, time.Now())
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), quiet, time.Second, "the channel was not held")
}

// Each spoken transmission records how long it waited for its channel, which
// staffing splits a position on; a datalink one waits for nobody and records
// nothing (#1103).
func TestASpokenTransmissionRecordsItsWaitForTheChannel(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	occupancy := redisstore.NewOccupancyStore(client)
	worker, err := transmission.NewWorker(
		&aFrequency{records: []flight.Record{tunedIn(now, airtimeFlight, airtimeChannel)}},
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "waits", Roles: []contract.Role{contract.RoleGround},
			Now: func() time.Time { return now }, Occupancy: occupancy, Waits: occupancy},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	f := &frequency{t: t, worker: worker, streams: streams, now: now}

	f.decideBy("pdc-1", contract.CategoryInstruction, "Air Canada one two three, cleared to Toronto.", now, true)
	_, count, err := occupancy.WaitedFor(t.Context(), airtimeChannel, channel.Site{}, 5*time.Minute, now)
	require.NoError(t, err)
	assert.Zero(t, count, "a datalink clearance waits for nobody")

	f.decideBy("taxi-1", contract.CategoryInstruction, "Air Canada one two three, taxi to runway two four.", now, false)
	_, count, err = occupancy.WaitedFor(t.Context(), airtimeChannel, channel.Site{}, 5*time.Minute, now)
	require.NoError(t, err)
	assert.Equal(t, 1, count, "a spoken one records its wait")
}
