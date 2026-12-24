package runtime_test

import (
	"context"
	"fmt"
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

func TestAFlightsInputsGoToTheStreamOfWhoeverFliesIt(t *testing.T) {
	assert.Equal(t, "controller-input-tower-pilot", atcruntime.InputStreamFor(contract.RoleTower, "fd1deb9b2529b195"))
	assert.Equal(t, "controller-input-tower", atcruntime.InputStreamFor(contract.RoleTower, "ai:tt:56544:20261206"))
}

// On 6 December AI aircraft waiting on a provider that was timing out held all
// 64 inputs Tower may claim, and a real pilot's "ready for departure" at
// Bristol was decided 588 seconds after it was pressed, from far down the same
// stream. Here the fleet's claim is full and hundreds more are unread.
func TestARealPilotIsDecidedWhileTheFleetsClaimIsFull(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	var stuck atomic.Int64
	var pilotMarked atomic.Bool
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if contract.IsForSimulated(ctx) {
			stuck.Add(1)
			<-ctx.Done()
			return contract.ModelResponse{}, ctx.Err()
		}
		pilotMarked.Store(true)
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: model}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	publish := func(eventID, flightID string) {
		input := radioCheckInput()
		input.EventID, input.Transcript.TurnID, input.Flight.ID = eventID, eventID, flightID
		input.OccurredAt = time.Now().UTC()
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(t.Context(), atcruntime.InputStreamFor(contract.RoleGround, flightID), envelope)
		require.NoError(t, err)
	}
	for i := range 564 {
		publish(fmt.Sprintf("ai-turn-%d", i), fmt.Sprintf("ai:tt:%d:20261206", i))
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var running []chan error
	for _, realPilots := range []bool{false, true} {
		worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
			Role: contract.RoleGround, Consumer: "console-1", RealPilots: realPilots,
			ReadBlock: 20 * time.Millisecond,
		})
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		running = append(running, done)
	}
	require.Eventually(t, func() bool { return stuck.Load() == 64 }, 10*time.Second, 10*time.Millisecond,
		"the fleet's claim is full")

	publish("pilot-turn", "fd1deb9b2529b195")
	require.Eventually(t, func() bool {
		outcomes, err := streams.Tail(t.Context(), atcruntime.ControllerOutcomeStream(contract.RoleGround), 1)
		return err == nil && len(outcomes) == 1 && outcomes[0].Event.ID == "pilot-turn:outcome"
	}, time.Second, 10*time.Millisecond, "the real pilot waited behind the fleet")
	assert.True(t, pilotMarked.Load())
	assert.Equal(t, int64(64), stuck.Load(), "the fleet is still where it was")

	cancel()
	for _, done := range running {
		assert.NoError(t, <-done)
	}
}
