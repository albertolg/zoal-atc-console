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
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// The live failure this file exists for.
//
// An aircraft moving puts a world change in front of every role working it
// every couple of seconds, and a controller declines almost all of them in a
// microsecond. A pilot's transcript takes three seconds, nearly all of it a
// language model. When declining cost a state version, the slow turn could
// never win its compare-and-set: it read version V, thought for three seconds,
// and by the time it committed the world had moved it twice. The conflict then
// failed the whole role's worker, which left the input unacknowledged, which
// brought it back to conflict again — a loop that paid for a model call every
// lap and never answered the pilot.

func worldChangeInput(id string) contract.Input {
	return contract.Input{
		EventID: id, Kind: contract.InputWorldChanged,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: 121900000},
		Station:    contract.StationView{ID: "ground", Role: contract.RoleGround, FrequencyHz: 121900000},
		OccurredAt: time.Now().UTC(),
		WorldEvent: &contract.WorldEvent{Kind: "position_report"},
	}
}

func TestATurnThatDecidedNothingDoesNotConsumeAStateVersion(t *testing.T) {
	store := atcruntime.NewMemoryStateStore()
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	for _, id := range []string{"world-1", "world-2", "world-3"} {
		result, err := host.Execute(context.Background(), worldChangeInput(id))
		require.NoError(t, err)
		require.Nil(t, result.Transmission, "an aircraft merely moving is not a reason to transmit")
		snapshot, err := store.Load(context.Background(), ref)
		require.NoError(t, err)
		assert.Equal(t, uint64(0), snapshot.Version, "%s consumed a version without deciding anything", id)
	}

	// The declined turns are still recorded, so a redelivery republishes the
	// same outcome rather than running policy again.
	turn, found, err := store.LoadTurn(context.Background(), ref, "world-2")
	require.NoError(t, err)
	require.True(t, found, "a declined turn must still be in the inbox")
	assert.NotEmpty(t, turn.Outcome.NoActionReason, "not transmitting is a decision and says why")
}

func TestASlowTurnStillCommitsWhileTheAircraftKeepsMoving(t *testing.T) {
	store := atcruntime.NewMemoryStateStore()
	thinking, release := make(chan struct{}), make(chan struct{})
	slow := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		close(thinking)
		select {
		case <-release:
		case <-ctx.Done():
			return contract.ModelResponse{}, ctx.Err()
		}
		return contract.ModelResponse{
			RequestID: request.ID,
			Text:      `{"intent":"radio_check","confidence":0.99,"slots":{}}`,
		}, nil
	})
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: slow}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	type outcome struct {
		result atcruntime.Result
		err    error
	}
	answered := make(chan outcome, 1)
	go func() {
		result, err := host.Execute(context.Background(), radioCheckInput())
		answered <- outcome{result, err}
	}()

	<-thinking
	for _, id := range []string{"world-1", "world-2", "world-3", "world-4"} {
		_, err := host.Execute(context.Background(), worldChangeInput(id))
		require.NoError(t, err)
	}
	close(release)

	answer := <-answered
	require.NoError(t, answer.err, "the pilot's turn lost its commit to an aircraft taxiing")
	require.NotNil(t, answer.result.Transmission)
	assert.Equal(t, "TEST123, you are unreadable.", answer.result.Transmission.Text)
}

// conflictingStore is a state store that loses the first attempts at a commit,
// the way a second console holding the same flight does.
type conflictingStore struct {
	atcruntime.StateStore
	conflicts int
}

func (s *conflictingStore) Commit(ctx context.Context, request atcruntime.CommitRequest) (atcruntime.CommitResult, error) {
	if s.conflicts > 0 {
		s.conflicts--
		return atcruntime.CommitResult{Status: atcruntime.CommitConflict}, nil
	}
	return s.StateStore.Commit(ctx, request)
}

func TestWorkerDecidesAContendedTurnAgainRatherThanFailingTheRole(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	modelCalls := 0
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(&modelCalls)}))
	require.NoError(t, err)
	store := &conflictingStore{
		StateStore: redisstore.NewControllerStateStore(stateClient),
		conflicts:  2,
	}
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	outcomeStream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.NoError(t, streams.EnsureGroup(context.Background(), outcomeStream, "test-readers"))

	input := radioCheckInput()
	input.OccurredAt = time.Now().UTC()
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "contended-instance",
		ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Hour,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	deliveries, err := streams.ReadNew(context.Background(), outcomeStream, "test-readers", "assertion-reader", 1, 2*time.Second)
	require.NoError(t, err)
	require.Len(t, deliveries, 1, "two lost commits took the role's worker down with them")
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done, "a contended commit is not a component failure")

	var output atcruntime.OutcomeEvent
	require.NoError(t, json.Unmarshal(deliveries[0].Event.Payload, &output))
	require.NotNil(t, output.Outcome.Transmission)
	assert.Equal(t, "TEST123, you are unreadable.", output.Outcome.Transmission.Text)
	assert.Equal(t, 0, store.conflicts, "the test did not actually contend the commit")
}

func TestWorkerLeavesATurnPendingWhenItCanNeverWinTheCommit(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	store := &conflictingStore{
		StateStore: redisstore.NewControllerStateStore(stateClient),
		conflicts:  100,
	}
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	input := radioCheckInput()
	input.OccurredAt = time.Now().UTC()
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "outgunned-instance",
		ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Hour, CommitAttempts: 2,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	// It stays unacknowledged rather than dead-lettered: it is a good turn that
	// kept arriving at a bad moment, and stale reclaim will bring it back.
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 1
	}, 2*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-done, "losing every commit is still not a component failure")

	dead := pendingControllerInputs(streamClient, contract.RoleGround)
	assert.Equal(t, int64(1), dead, "the turn must be waiting for reclaim, not thrown away")
}

// An outcome published again after recovery says when it was decided, not
// when it was recovered: activation orders a flight's handoffs by it.
func TestARecoveredOutcomeKeepsWhenItWasDecided(t *testing.T) {
	store := atcruntime.NewMemoryStateStore()
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	input := radioCheckInput()
	input.ReceivedAt = time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	first, err := host.Execute(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, input.ReceivedAt, first.DecidedAt)

	input.ReceivedAt = input.ReceivedAt.Add(time.Minute)
	again, err := host.Execute(context.Background(), input)
	require.NoError(t, err)
	require.True(t, again.Duplicate)
	assert.Equal(t, first.DecidedAt, again.DecidedAt.UTC())
}
