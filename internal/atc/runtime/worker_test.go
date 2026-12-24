package runtime_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

func radioCheckModel(calls *int) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if calls != nil {
			*calls++
		}
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
}

func TestWorkerRecoversCommittedOutcomeAfterPublisherCrash(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	modelCalls := 0
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(&modelCalls)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	input := radioCheckInput()
	input.OccurredAt = time.Now().UTC()
	committed, err := host.Execute(context.Background(), input)
	require.NoError(t, err)
	require.NotNil(t, committed.Transmission)

	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	require.NoError(t, err)
	outcomeStream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.NoError(t, streams.EnsureGroup(context.Background(), outcomeStream, "test-readers"))
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "replacement-instance",
		ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Millisecond,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	deliveries, err := streams.ReadNew(context.Background(), outcomeStream, "test-readers", "assertion-reader", 1, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	assert.Equal(t, "turn-1:outcome", deliveries[0].Event.ID)
	assert.Equal(t, event.TypeControllerOutcome, deliveries[0].Event.Type)
	var output atcruntime.OutcomeEvent
	require.NoError(t, json.Unmarshal(deliveries[0].Event.Payload, &output))
	assert.Equal(t, uint64(1), output.StateVersion)
	require.NotNil(t, output.Outcome.Transmission)
	assert.Equal(t, "turn-1:tx", output.Outcome.Transmission.ID)
	assert.Equal(t, "TEST123, you are unreadable.", output.Outcome.Transmission.Text)
	assert.Equal(t, 1, modelCalls, "Redis outbox recovery must not repeat model judgement")
}

func TestWorkerDeadLettersAndAcknowledgesAnUnsupportedSchema(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	deadStream := atcruntime.ControllerDeadLetterStream(contract.RoleGround)
	require.NoError(t, streams.EnsureGroup(context.Background(), deadStream, "test-dead-readers"))

	input := radioCheckInput()
	input.OccurredAt = time.Now().UTC()
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	require.NoError(t, err)
	envelope.SchemaVersion = 99
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "schema-test",
		ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Millisecond,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	deliveries, err := streams.ReadNew(context.Background(), deadStream, "test-dead-readers", "assertion-reader", 1, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	var dead atcruntime.DeadLetter
	require.NoError(t, json.Unmarshal(deliveries[0].Event.Payload, &dead))
	assert.Contains(t, dead.Reason, "schema 99 was published by a newer console")
	assert.Zero(t, pendingControllerInputs(streamClient, contract.RoleGround))
}

func pendingControllerInputs(client *redisstore.Client, role contract.Role) int64 {
	pending, err := client.Raw().XPending(
		context.Background(),
		client.Key("stream", atcruntime.ControllerInputStream(role)),
		atcruntime.ControllerConsumerGroup(role),
	).Result()
	if err != nil {
		return -1
	}
	return pending.Count
}

// A radio is a broadcast. Every pilot on the frequency hears every word, and
// the callsign in front of a clearance is the only thing that says whose it is.
// With one aircraft connected the omission is invisible; with two it is
// somebody taking a runway that was given to somebody else.
func TestATransmissionMustNameTheAircraftItIsFor(t *testing.T) {
	runner := atcruntime.NewRunner(atcruntime.NewMemoryStateStore(), atcruntime.RunnerConfig{})

	input := contract.Input{
		EventID: "turn-1", Kind: contract.InputPilotTranscript,
		OccurredAt: time.Now().UTC(),
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "ACA123"},
		Station:    contract.StationView{ID: "S1", Role: contract.RoleGround},
		Transcript: &contract.Transcript{Text: "radio check", Confidence: 1, TurnID: "turn-1"},
	}

	_, err := runner.Execute(context.Background(), speaking("Readability five."), input)
	require.Error(t, err, "a transmission naming nobody was allowed onto a shared frequency")
	assert.Contains(t, err.Error(), "ACA123")
	assert.Contains(t, err.Error(), "every pilot on the frequency will hear it")

	_, err = runner.Execute(context.Background(), speaking("ACA123, readability five."), input)
	assert.NoError(t, err)
}

// A flight the console has no name for is a different problem. Refusing to
// speak to an aircraft whose simulator never said what it was called would mute
// a pilot rather than protect one.
func TestAnUnnamedFlightIsStillAnswered(t *testing.T) {
	runner := atcruntime.NewRunner(atcruntime.NewMemoryStateStore(), atcruntime.RunnerConfig{})

	_, err := runner.Execute(context.Background(), speaking("Readability five."), contract.Input{
		EventID: "turn-2", Kind: contract.InputPilotTranscript,
		OccurredAt: time.Now().UTC(),
		Flight:     contract.FlightView{ID: "flight-2"},
		Station:    contract.StationView{ID: "S1", Role: contract.RoleGround},
		Transcript: &contract.Transcript{Text: "radio check", Confidence: 1, TurnID: "turn-2"},
	})
	assert.NoError(t, err)
}

// speaking is a controller that says one fixed thing, so these assertions are
// about the framework's guarantee rather than any role's phraseology.
type speaking string

func (speaking) Definition() contract.Definition {
	return contract.Definition{
		Role: contract.RoleGround, Name: "speaking", StateSchema: 1,
		Subscriptions: []contract.InputKind{contract.InputPilotTranscript},
	}
}

func (speaking) InitialState() json.RawMessage { return json.RawMessage(`{}`) }

func (s speaking) Handle(context.Context, contract.Turn) (contract.Outcome, error) {
	return contract.Outcome{Transmission: &contract.Transmission{
		ID: "tx-1", Role: contract.RoleGround, Text: string(s),
	}}, nil
}

func (speaking) Reduce(state json.RawMessage, _ []contract.DomainEvent) (json.RawMessage, error) {
	return state, nil
}

// A decision the runtime will not commit is refused for that input, not for
// the role. It names nobody now and it will name nobody on every retry, so the
// worker dead-letters it and goes on deciding: XFL550's check-in, refused 197
// times, restarted Center on each and every other pilot waited behind it.
func TestWorkerDeadLettersARefusedOutcomeAndKeepsDeciding(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(speaking("Readability five."))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	ctx := context.Background()
	deadStream := atcruntime.ControllerDeadLetterStream(contract.RoleGround)
	outcomeStream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.NoError(t, streams.EnsureGroup(ctx, deadStream, "test-dead-readers"))
	require.NoError(t, streams.EnsureGroup(ctx, outcomeStream, "test-readers"))

	named := radioCheckInput()
	named.OccurredAt = time.Now().UTC()
	// Unnamed, so the same words are allowed: the input after the refused one.
	unnamed := radioCheckInput()
	unnamed.EventID, unnamed.Transcript.TurnID = "turn-2", "turn-2"
	unnamed.Flight.ID, unnamed.Flight.Callsign = "flight-2", ""
	unnamed.OccurredAt = time.Now().UTC()
	for _, input := range []contract.Input{named, unnamed} {
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(ctx, atcruntime.ControllerInputStream(contract.RoleGround), envelope)
		require.NoError(t, err)
	}

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "refusal-test",
		ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Millisecond,
	})
	require.NoError(t, err)
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- worker.Run(running) }()

	dead, err := streams.ReadNew(ctx, deadStream, "test-dead-readers", "assertion-reader", 1, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, dead, 1)
	outcomes, err := streams.ReadNew(ctx, outcomeStream, "test-readers", "assertion-reader", 1, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, outcomes, 1)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, time.Second, 10*time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("the worker stopped on a refused outcome: %v", err)
	default:
	}
	cancel()
	require.NoError(t, <-done)

	var letter atcruntime.DeadLetter
	require.NoError(t, json.Unmarshal(dead[0].Event.Payload, &letter))
	assert.Equal(t, "turn-1", letter.EventID)
	assert.Contains(t, letter.Reason, "does not name TEST123")
	assert.Equal(t, "turn-2:outcome", outcomes[0].Event.ID)
}
