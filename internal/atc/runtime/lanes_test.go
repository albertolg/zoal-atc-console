package runtime_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// One flight's slow decision is that flight's wait, not the facility's. Into
// Toronto Ground stood a pilot by for a garbled transmission and reasoned about
// it for five minutes, and every other input on Ground queued behind it.
func TestAFlightWaitingOnTheModelDoesNotHoldUpAnother(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	release := make(chan struct{})
	model := contract.LanguageModelFunc(func(ctx context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if strings.HasPrefix(request.ID, "slow-turn") {
			select {
			case <-release:
			case <-ctx.Done():
				return contract.ModelResponse{}, ctx.Err()
			}
		}
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: model}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	publish := func(eventID, flightID, callsign string) {
		input := radioCheckInput()
		input.EventID = eventID
		input.Transcript.TurnID = eventID
		input.Flight.ID = flightID
		input.Flight.Callsign = callsign
		input.OccurredAt = time.Now().UTC()
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
		require.NoError(t, err)
	}
	publish("slow-turn", "flight-slow", "SLOW1")
	publish("next-turn", "flight-next", "NEXT2")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "console-1", ReadBlock: 20 * time.Millisecond,
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 1
	}, 5*time.Second, 20*time.Millisecond, "the other flight was answered while the first was still thinking")

	close(release)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	assert.NoError(t, <-done)
}
