package runtime_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Ground's guidance went out after every turn, and a taxiing aircraft's
// position report is a turn every two seconds: each replica sent the cockpit
// the same route about once a second. Guidance goes out when it changes, and
// whenever the cockpit tunes the position or reconnects, because that cockpit
// may have nothing lit.
func TestGuidanceIsPublishedWhenItChangesOrIsAskedFor(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: &contract.AbsentModel{}}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	wanted := func(id string) contract.Input {
		input := radioCheckInput()
		input.EventID, input.Kind, input.Transcript = id, contract.InputMenuWanted, nil
		input.MenuWanted = &contract.MenuWanted{}
		input.OccurredAt = time.Now().UTC()
		return input
	}
	pressed := func(id string, ordinal uint64) contract.Input {
		input := radioCheckInput()
		input.EventID, input.OccurredAt = id, time.Now().UTC()
		input.Transcript = &contract.Transcript{
			Text: "Ground, TEST123, radio check", Confidence: 1, TurnID: id, Ordinal: ordinal,
			Selection: &contract.Selection{Key: "radio_check"},
		}
		return input
	}
	inputs := []contract.Input{wanted("menu-1"), pressed("turn-2", 1), pressed("turn-3", 2), wanted("menu-4")}
	for _, input := range inputs {
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
		require.NoError(t, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "console-1",
		ReadBlock: 20 * time.Millisecond,
		Guidance:  redisstore.NewGuidanceMarkStore(stateClient),
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	require.Eventually(t, func() bool {
		menus, err := streams.Tail(context.Background(), atcruntime.ControllerMenuStream, 10)
		return err == nil && len(menus) == len(inputs) &&
			pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	lights, err := streams.Tail(context.Background(), atcruntime.ControllerGuidanceStream, 10)
	require.NoError(t, err)
	var after []string
	for _, light := range lights {
		after = append(after, light.Event.ID)
	}
	assert.Equal(t, []string{"menu-1:guidance", "menu-4:guidance"}, after,
		fmt.Sprintf("the two radio checks changed nothing lit: %v", after))
}
