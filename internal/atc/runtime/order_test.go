package runtime_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Two consoles share one role's consumer group, and the group hands a
// flight's consecutive inputs to whichever reads next. The second must not
// be decided while the first is still being decided on the other console:
// a compare-and-set keeps neither from losing the other's write, but it does
// not say which went first.
func TestTwoConsolesDecideOneFlightsInputsInOrder(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	release := make(chan struct{})
	var mu sync.Mutex
	var asked []string
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		mu.Lock()
		asked = append(asked, request.ID)
		mu.Unlock()
		if strings.HasPrefix(request.ID, "first-turn") {
			select {
			case <-release:
			case <-ctx.Done():
				return contract.ModelResponse{}, ctx.Err()
			}
		}
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	askedFor := func(prefix string) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, id := range asked {
			if strings.HasPrefix(id, prefix) {
				return true
			}
		}
		return false
	}
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: model}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	publish := func(eventID string) {
		input := radioCheckInput()
		input.EventID = eventID
		input.Transcript.TurnID = eventID
		input.OccurredAt = time.Now().UTC()
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
		require.NoError(t, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := func(consumer string) chan error {
		worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
			Role: contract.RoleGround, Consumer: consumer, MaxInFlight: 1,
			ReadBlock: 20 * time.Millisecond, BatchSize: 1,
		})
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		return done
	}

	publish("first-turn")
	first := start("console-1")
	require.Eventually(t, func() bool { return askedFor("first-turn") }, 5*time.Second, 10*time.Millisecond)

	publish("second-turn")
	second := start("console-2")
	time.Sleep(500 * time.Millisecond)
	assert.False(t, askedFor("second-turn"),
		"the second console decided the flight's second turn while the first was still being decided")

	close(release)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0 && askedFor("second-turn")
	}, 5*time.Second, 20*time.Millisecond)

	outcomes, err := streams.Tail(context.Background(), atcruntime.ControllerOutcomeStream(contract.RoleGround), 10)
	require.NoError(t, err)
	var order []string
	for _, outcome := range outcomes {
		order = append(order, outcome.Event.ID)
	}
	assert.Equal(t, []string{"first-turn:outcome", "second-turn:outcome"}, order)
	cancel()
	assert.NoError(t, <-first)
	assert.NoError(t, <-second)
}

// A console scaled down in the middle of a decision gives what it held back,
// and another console answers the pilot at once instead of after the claim
// lapses.
func TestAStoppingConsoleHandsItsUnfinishedInputsOver(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	var mu sync.Mutex
	stopping := true
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		mu.Lock()
		hang := stopping
		mu.Unlock()
		if hang {
			<-ctx.Done()
			return contract.ModelResponse{}, ctx.Err()
		}
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	host, streams := groundAskedForARadioCheck(t, stateClient, streamClient, model)

	start := func(ctx context.Context, consumer string) chan error {
		worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
			Role: contract.RoleGround, Consumer: consumer,
			ReadBlock: 20 * time.Millisecond, ClaimIdle: 30 * time.Second,
		})
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		return done
	}
	oldCtx, stopOld := context.WithCancel(context.Background())
	old := start(oldCtx, "console-old")
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 1
	}, 5*time.Second, 10*time.Millisecond)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	stopping = false
	mu.Unlock()
	stopOld()
	require.NoError(t, <-old)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replacement := start(ctx, "console-new")
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond, "the pilot waited for the stopped console's claim to lapse")
	cancel()
	assert.NoError(t, <-replacement)
}

// A console that stopped released the earlier input of a flight, and the
// console waiting behind it has no room to claim anything: everything it
// holds is waiting too. It takes the input it is waiting on itself rather
// than wait for a reclaim its full claim never runs. On 2 December a rollout
// left two consoles holding 64 inputs each behind two the stopped console
// had released, and Approach and Center stopped for ten minutes.
func TestAConsoleWithNoRoomTakesTheReleasedInputItWaitsOn(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: model}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	stream := atcruntime.ControllerInputStream(contract.RoleGround)
	group := atcruntime.ControllerConsumerGroup(contract.RoleGround)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	publish := func(eventID string) {
		input := radioCheckInput()
		input.EventID = eventID
		input.Transcript.TurnID = eventID
		input.OccurredAt = time.Now().UTC()
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(ctx, stream, envelope)
		require.NoError(t, err)
	}
	require.NoError(t, streams.EnsureGroup(ctx, stream, group))
	publish("first-turn")
	held, err := streams.ReadNew(ctx, stream, group, "console-stopped", 1, 20*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, held, 1)
	publish("second-turn")

	claimIdle := 30 * time.Second
	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "console-1", MaxInFlight: 1,
		ReadBlock: 20 * time.Millisecond, BatchSize: 1, ClaimIdle: claimIdle,
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 2
	}, 5*time.Second, 10*time.Millisecond)
	time.Sleep(200 * time.Millisecond)

	// The stopped console hands its input back the way it does on stopping.
	require.NoError(t, streams.Release(ctx, stream, group, "console-stopped", claimIdle, held[0].EntryID))

	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond, "the console waited behind an input nobody would reclaim")

	outcomes, err := streams.Tail(ctx, atcruntime.ControllerOutcomeStream(contract.RoleGround), 10)
	require.NoError(t, err)
	var order []string
	for _, outcome := range outcomes {
		order = append(order, outcome.Event.ID)
	}
	assert.Equal(t, []string{"first-turn:outcome", "second-turn:outcome"}, order)
	cancel()
	assert.NoError(t, <-done)
}
