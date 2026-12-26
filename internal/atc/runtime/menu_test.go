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

// A position's menu goes out after every turn it decides and whenever the
// cockpit asks for it. It travels on its own stream and never on the outcome
// stream, which activation reads to learn which roles hold state about a
// flight; asking for it commits nothing.
func TestAMenuIsPublishedApartFromOutcomes(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: &contract.AbsentModel{}}))
	require.NoError(t, err)
	store := redisstore.NewControllerStateStore(stateClient)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	wanted := radioCheckInput()
	wanted.EventID, wanted.Kind, wanted.Transcript = "menu-1", contract.InputMenuWanted, nil
	wanted.MenuWanted = &contract.MenuWanted{}
	wanted.OccurredAt = time.Now().UTC()
	pressed := radioCheckInput()
	pressed.EventID = "turn-2"
	pressed.OccurredAt = time.Now().UTC()
	pressed.Transcript = &contract.Transcript{
		Text: "Ground, TEST123, radio check", Confidence: 1, TurnID: "turn-2", Ordinal: 1,
		Selection: &contract.Selection{Key: "radio_check"},
	}
	heard := radioCheckInput()
	heard.EventID, heard.Kind, heard.Transcript = "said-3", contract.InputDeliveryResult, nil
	heard.OccurredAt = time.Now().UTC()
	heard.Delivery = &contract.DeliveryResult{TransmissionID: "said", Delivered: true, Generation: 7}
	for _, input := range []contract.Input{wanted, pressed, heard} {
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
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	// Until both menus are out: "nothing pending" is also true before the
	// worker has read anything at all.
	require.Eventually(t, func() bool {
		menus, err := streams.Tail(context.Background(), atcruntime.ControllerMenuStream, 10)
		return err == nil && len(menus) == 3 &&
			pendingControllerInputs(streamClient, contract.RoleGround) == 0
	}, 5*time.Second, 20*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	menus, err := streams.Tail(context.Background(), atcruntime.ControllerMenuStream, 10)
	require.NoError(t, err)
	require.Len(t, menus, 3, "one for the request, one after the pressed call, one after a transmission was heard")
	var first atcruntime.MenuEvent
	require.NoError(t, json.Unmarshal(menus[0].Event.Payload, &first))
	assert.Equal(t, contract.RoleGround, first.Role)
	assert.Equal(t, contract.FrequencyHz(121900000), first.FrequencyHz)
	_, offered := first.Menu.Offered("radio_check")
	assert.True(t, offered)
	// The request is marked as asked for, so a carrier sends it whatever the
	// cockpit was last sent; the menu after a turn is not.
	var second atcruntime.MenuEvent
	require.NoError(t, json.Unmarshal(menus[1].Event.Payload, &second))
	assert.True(t, first.Wanted)
	assert.False(t, second.Wanted)
	// Only the menu decided once the pilot had heard something says so.
	var third atcruntime.MenuEvent
	require.NoError(t, json.Unmarshal(menus[2].Event.Payload, &third))
	assert.Equal(t, []uint64{0, 0, 7}, []uint64{first.Heard, second.Heard, third.Heard})
	assert.NotEmpty(t, first.Fingerprint)
	assert.NotEmpty(t, second.Fingerprint)

	outcomes, err := streams.Tail(context.Background(), atcruntime.ControllerOutcomeStream(contract.RoleGround), 10)
	require.NoError(t, err)
	require.Len(t, outcomes, 2, "the menu request is not an outcome")
	var outcome atcruntime.OutcomeEvent
	require.NoError(t, json.Unmarshal(outcomes[0].Event.Payload, &outcome))
	require.NotNil(t, outcome.Outcome.Transmission, "the pressed radio check was answered with no model")
	assert.Contains(t, outcome.Outcome.Transmission.Text, "TEST123")

	// Guidance is published beside the menu, on a stream of its own. With no
	// taxi cleared it is empty, and is published anyway because that is how
	// lights already lit go out.
	lights, err := streams.Tail(context.Background(), atcruntime.ControllerGuidanceStream, 10)
	require.NoError(t, err)
	require.Len(t, lights, 3, "after the request and after each turn")
	var dark atcruntime.GuidanceEvent
	require.NoError(t, json.Unmarshal(lights[1].Event.Payload, &dark))
	assert.Equal(t, contract.RoleGround, dark.Role)
	assert.True(t, dark.Guidance.IsZero())
}
