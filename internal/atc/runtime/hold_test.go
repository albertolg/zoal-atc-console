package runtime_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// groundAskedForARadioCheck is a console hosting Ground with a model, and one
// radio check published for it to answer.
func groundAskedForARadioCheck(t *testing.T, stateClient, streamClient *redisstore.Client, model contract.LanguageModel) (*atcruntime.Host, *redisstore.Streams) {
	t.Helper()
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: model}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	input := radioCheckInput()
	input.OccurredAt = time.Now().UTC()
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)
	return host, streams
}

// A turn a console is still working on is not stale. The model takes longer
// than the claim window, and a second console that took the turn back asked the
// model the same question again — every turn twice, each answer slower for the
// other. The console working it renews its claim; the model is asked once.
func TestATurnStillBeingDecidedIsNotTakenByAnotherConsole(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	var calls atomic.Int32
	slow := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		calls.Add(1)
		select {
		case <-time.After(900 * time.Millisecond):
		case <-ctx.Done():
			return contract.ModelResponse{}, ctx.Err()
		}
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	host, streams := groundAskedForARadioCheck(t, stateClient, streamClient, slow)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 2)
	for _, consumer := range []string{"console-1", "console-2"} {
		worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
			Role: contract.RoleGround, Consumer: consumer,
			ReadBlock: 20 * time.Millisecond, ClaimIdle: 150 * time.Millisecond,
		})
		require.NoError(t, err)
		go func() { done <- worker.Run(ctx) }()
	}

	require.Eventually(t, func() bool {
		return calls.Load() > 0 && pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	assert.Equal(t, int32(1), calls.Load(), "the turn was decided once, by the console holding it")
}
