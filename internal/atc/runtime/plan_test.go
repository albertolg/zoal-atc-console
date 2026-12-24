package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// planning is a module that intends something after every turn it decides,
// and nothing once it has decided two.
type planning struct {
	contract.Module
}

func (p *planning) Plan(_ context.Context, turn contract.Turn) (contract.Plan, error) {
	if turn.StateVersion >= 2 {
		return contract.Plan{}, nil
	}
	return contract.Plan{Marks: []contract.PlanMark{{
		Kind: "top_of_descent", Point: geo.At(45.3, -75.6), DueInNM: contract.Due(12.34),
	}}}, nil
}

// A position's plan is kept after every turn it decides, apart from its
// outcome, and a plan with nothing in it removes the last one, so a top of
// descent already acted on stops being drawn.
func TestAPlanIsKeptAfterEveryTurnAndClearedWhenEmpty(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(&planning{ground.New(ground.Dependencies{Model: &contract.AbsentModel{}})})
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	plans := redisstore.NewPlanStore(stateClient)

	publish := func(id string) {
		input := radioCheckInput()
		input.EventID, input.OccurredAt = id, time.Now().UTC()
		input.Transcript = &contract.Transcript{Text: "Ground, TEST123, radio check", Confidence: 1, TurnID: id, Ordinal: 1}
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
		require.NoError(t, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "console-1", Plans: plans,
		ReadBlock: 20 * time.Millisecond,
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	flightID := radioCheckInput().Flight.ID
	publish("turn-1")
	require.Eventually(t, func() bool {
		kept, err := plans.Plans(context.Background(), flightID)
		return err == nil && len(kept) == 1
	}, 5*time.Second, 20*time.Millisecond)
	kept, err := plans.Plans(context.Background(), flightID)
	require.NoError(t, err)
	assert.Equal(t, contract.RoleGround, kept[0].Role)
	require.Len(t, kept[0].Plan.Marks, 1)
	assert.Equal(t, 12.3, *kept[0].Plan.Marks[0].DueInNM)

	publish("turn-2")
	require.Eventually(t, func() bool {
		kept, err := plans.Plans(context.Background(), flightID)
		return err == nil && len(kept) == 0
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)
}
