package transmission_test

import (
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
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// acknowledge is a cockpit answering for what it played: result published to
// the delivery stream and read back by the worker.
func acknowledge(t *testing.T, streams *redisstore.Streams, worker *transmission.Worker, id string,
	result gateway.DeliveryResult) {
	t.Helper()
	ctx := t.Context()
	ack, err := event.New(id, event.TypeDeliveryResult, result.At, result)
	require.NoError(t, err)
	require.NoError(t, streams.EnsureGroup(ctx, gateway.DeliveryStream, transmission.AcknowledgeGroup))
	_, err = streams.Publish(ctx, gateway.DeliveryStream, ack)
	require.NoError(t, err)
	acks, err := streams.ReadNew(ctx, gateway.DeliveryStream, transmission.AcknowledgeGroup, "r", 8, 50*time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, worker.Acknowledge(ctx, acks))
}

// played is the aircraft's cockpit saying it has played the one transmission
// that reached it.
func (f *frequency) played() {
	f.t.Helper()
	sent := heardBy(f.t, f.streams, airtimeFlight)
	require.Len(f.t, sent, 1)
	acknowledge(f.t, f.streams, f.worker, "flight-a:delivery-1", gateway.DeliveryResult{
		FlightID: airtimeFlight, Generation: sent[0].Generation, OK: true, At: f.now,
	})
}

// newHeardFrequency is newFrequency with a record of who is still hearing what
// was said on it.
func newHeardFrequency(t *testing.T) (*frequency, *redisstore.HearingStore) {
	t.Helper()
	hearings := redisstore.NewHearingStore(sharedRedis(t))
	return newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Hearings = hearings }), hearings
}

// A transmission to an AI aircraft is owed by every real pilot on the channel
// whose cockpit says when it has played something overheard (#1135): the AI
// aircraft is told which hearing to wait on, each such pilot is asked to
// answer it, and the answer, back through the delivery stream, settles it. A
// real pilot whose cockpit cannot answer still hears it and is owed nothing,
// and another AI aircraft owes nothing either.
func TestAnAITransmissionWaitsForTheRealPilotsOnTheChannel(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	hearings := redisstore.NewHearingStore(client)
	const addressee = flight.SimulatedPrefix + "JZA450"
	worker, err := transmission.NewWorker(
		&aFrequency{records: []flight.Record{
			tunedIn(now, addressee, airtimeChannel), tunedIn(now, "real-new", airtimeChannel, wire.CapabilityHeardAck),
			tunedIn(now, "real-old", airtimeChannel), tunedIn(now, flight.SimulatedPrefix+"POE21", airtimeChannel),
		}},
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "heard", Roles: []contract.Role{contract.RoleGround},
			Now: func() time.Time { return now }, Hearings: hearings},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	decided, err := event.New("taxi-1", event.TypeControllerOutcome, now, atcruntime.OutcomeEvent{
		InputEventID: "taxi-1:input", Role: contract.RoleGround, FlightID: addressee, StationID: airtimeStation,
		Outcome: contract.Outcome{Transmission: &contract.Transmission{
			ID: "taxi-1", Role: contract.RoleGround, StationID: airtimeStation, FrequencyHz: airtimeChannel,
			Category: contract.CategoryInstruction, Text: "Jazz four fifty, taxi via Alpha.",
		}},
	})
	require.NoError(t, err)
	decided.FlightID = addressee
	require.NoError(t, worker.Process(ctx, stream, event.Delivery{Event: decided}))

	require.NoError(t, streams.EnsureGroup(ctx, gateway.EgressStream(addressee), "heard-test"))
	deliveries, err := streams.ReadNew(ctx, gateway.EgressStream(addressee), "heard-test", "r", 8, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	var egress gateway.Egress
	require.NoError(t, json.Unmarshal(deliveries[0].Event.Payload, &egress))
	assert.Equal(t, "taxi-1", egress.Hearing, "the AI aircraft is told what to wait on")

	owed, err := hearings.Owed(ctx, "taxi-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"real-new"}, owed, "only a cockpit that can answer is waited on")

	asked := heardBy(t, streams, "real-new")
	require.Len(t, asked, 1)
	assert.Equal(t, "taxi-1", asked[0].HeardID)
	plain := heardBy(t, streams, "real-old")
	require.Len(t, plain, 1, "a cockpit that cannot answer still hears it")
	assert.Empty(t, plain[0].HeardID)

	acknowledge(t, streams, worker, "real-new:heard-taxi-1", gateway.DeliveryResult{
		FlightID: "real-new", HeardID: "taxi-1", OK: true, At: now,
	})
	owed, err = hearings.Owed(ctx, "taxi-1")
	require.NoError(t, err)
	assert.Empty(t, owed, "heard")
}

// An AI pilot's call is said to the real pilots on its channel by its own
// cockpit before it is made (#1135), so the relay does not say it a second
// time when the call reaches the transcript stream.
func TestAnAICallIsAnnouncedOnceAndWaitedOn(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	hearings := redisstore.NewHearingStore(client)
	const ground = contract.FrequencyHz(121900000)
	const caller = flight.SimulatedPrefix + "JZA450"
	calls, err := transmission.NewCalls(&aFrequency{records: []flight.Record{
		tunedIn(now, caller, ground), tunedIn(now, "real-new", ground, wire.CapabilityHeardAck),
		tunedIn(now, "real-old", ground),
	}}, streams, transmission.CallsConfig{Consumer: "calls", CockpitAnnounces: true,
		Now: func() time.Time { return now }, Hearings: hearings}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	announced, err := calls.Announce(ctx, caller, "call-1", ground, "Ottawa Ground, JZA450, request taxi")
	require.NoError(t, err)
	assert.Equal(t, 2, announced.Listeners)
	assert.Equal(t, "call-1", announced.Hearing)
	owed, err := hearings.Owed(ctx, "call-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"real-new"}, owed)
	asked := heardBy(t, streams, "real-new")
	require.Len(t, asked, 1)
	assert.Equal(t, "call-1", asked[0].HeardID)
	assert.Equal(t, wire.SpeakerPilot, asked[0].Speaker)
	require.Len(t, heardBy(t, streams, "real-old"), 1)

	require.NoError(t, streams.EnsureGroup(ctx, turn.CompletedStream, transmission.CallsGroup))
	require.NoError(t, calls.Process(ctx, called(t, caller, turn.SourceMenu, "Ottawa Ground, JZA450, request taxi", ground, now)))
	assert.Empty(t, heardBy(t, streams, "real-new"), "said once, by the cockpit")
	assert.Empty(t, heardBy(t, streams, "real-old"))
}

// A controller waits for its own frequency (#1138): a routine transmission
// stays in line while the pilot the last one was for is still hearing it, and
// goes once that pilot's cockpit has played it. A safety alert does not wait.
func TestAControllerWaitsForTheFrequencyToBeHeardOut(t *testing.T) {
	ctx := t.Context()
	f, hearings := newHeardFrequency(t)

	f.decide("taxi-1", contract.CategoryInstruction, "Test one twenty three, taxi via Alpha.", f.now)
	f.decide("taxi-2", contract.CategoryInstruction, "Test one twenty three, give way to the Dash 8.", f.now.Add(time.Second))
	assert.Equal(t, []string{"Test one twenty three, taxi via Alpha."}, f.spoken(),
		"the second waits while the first is still being heard")
	owed, err := hearings.Owed(ctx, "taxi-1")
	require.NoError(t, err)
	assert.Equal(t, []string{airtimeFlight}, owed, "the pilot it was for holds the frequency")

	f.decide("alert", contract.CategorySafetyAlert, "Test one twenty three, stop immediately.", f.now.Add(2*time.Second))
	assert.Equal(t, []string{"Test one twenty three, stop immediately."}, f.spoken(), "a safety alert does not wait")

	require.NoError(t, hearings.Heard(ctx, "taxi-1", airtimeFlight))
	require.NoError(t, hearings.Heard(ctx, "alert", airtimeFlight))
	f.decide("taxi-3", contract.CategoryInstruction, "Test one twenty three, monitor tower.", f.now.Add(3*time.Second))
	assert.Equal(t, []string{"Test one twenty three, give way to the Dash 8."}, f.spoken(),
		"heard out: the next in line goes, and the one after waits for it")
}

// The pilot a transmission was for gives the frequency back with the
// speak_ack every cockpit sends for its own, whatever its version (#1138).
func TestTheAddresseesAckGivesTheFrequencyBack(t *testing.T) {
	ctx := t.Context()
	f, hearings := newHeardFrequency(t)

	f.decide("taxi-1", contract.CategoryInstruction, "Test one twenty three, taxi via Alpha.", f.now)
	f.played()
	owed, err := hearings.Owed(ctx, "taxi-1")
	require.NoError(t, err)
	assert.Empty(t, owed)
}

// An instruction the aircraft has heard and owes back leaves the channel to it
// for the readback window (#1143); one that asks for no readback does not.
func TestAHeardInstructionLeavesTheChannelToItsReadback(t *testing.T) {
	for _, readback := range []bool{true, false} {
		ctx := t.Context()
		client := sharedRedis(t)
		occupancy := redisstore.NewOccupancyStore(client)
		f := newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Occupancy = occupancy })

		stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
		decided, err := event.New("taxi-1", event.TypeControllerOutcome, f.now, atcruntime.OutcomeEvent{
			InputEventID: "taxi-1:input", Role: contract.RoleGround, FlightID: airtimeFlight, StationID: airtimeStation,
			Outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: "taxi-1", Role: contract.RoleGround, StationID: airtimeStation, FrequencyHz: airtimeChannel,
				Category: contract.CategoryInstruction, Text: "Test one twenty three, taxi via Alpha.",
				RequiresReadback: readback,
			}},
		})
		require.NoError(t, err)
		require.NoError(t, f.worker.Process(ctx, stream, event.Delivery{Event: decided}))
		f.played()

		// Past the controller's own claim on the channel, so only the window
		// is left to hold it.
		later := f.now.Add(30 * time.Second)
		require.NoError(t, occupancy.Release(ctx, airtimeChannel, channel.ControllerHolder(airtimeStation)))
		quiet, err := occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, f.now, channel.ControllerHolder(airtimeStation))
		require.NoError(t, err)
		if readback {
			assert.True(t, quiet.After(f.now), "kept for the readback")
			mine, err := occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, f.now, channel.ReadbackHolder(airtimeFlight))
			require.NoError(t, err)
			assert.False(t, mine.After(later), "but not against the aircraft it is kept for")
		} else {
			assert.Equal(t, f.now, quiet, "nothing owed back, nothing kept")
		}
	}
}
