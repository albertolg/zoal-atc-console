package runtime_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// recording is a controller that writes down every input it is asked to
// decide, and stalls on the one named stall until released.
type recording struct {
	mu      sync.Mutex
	decided []string
	stall   string
	release chan struct{}
}

func (*recording) Definition() contract.Definition {
	return contract.Definition{
		Role: contract.RoleCenter, Name: "recording", StateSchema: 1,
		Subscriptions: []contract.InputKind{contract.InputPilotTranscript, contract.InputWorldChanged, contract.InputCoordination},
	}
}

func (*recording) InitialState() json.RawMessage { return json.RawMessage(`{}`) }

func (r *recording) Handle(ctx context.Context, turn contract.Turn) (contract.Outcome, error) {
	if turn.Input.EventID == r.stall {
		select {
		case <-r.release:
		case <-ctx.Done():
			return contract.Outcome{}, ctx.Err()
		}
	}
	r.mu.Lock()
	r.decided = append(r.decided, turn.Input.EventID)
	r.mu.Unlock()
	return contract.Outcome{NoActionReason: "recorded"}, nil
}

func (*recording) Reduce(state json.RawMessage, _ []contract.DomainEvent) (json.RawMessage, error) {
	return state, nil
}

func (r *recording) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.decided...)
}

// A position report is a snapshot: of several waiting for one flight, only
// the newest is worth deciding. Into Montreal Centre on 28 November two AI
// aircraft each had a report every two seconds piling up behind a slow
// decision; they held 60 of the 64 inputs one console may claim, Centre fell
// six minutes behind, and a pilot's check-in went unanswered.
func TestConsecutivePositionReportsAreDecidedOnlyAsTheNewest(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	role := &recording{stall: "turn-1", release: make(chan struct{})}
	registry, err := atcruntime.NewRegistry(role)
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)

	publish := func(input contract.Input) {
		input.Flight = contract.FlightView{ID: "flight-1", Callsign: "ACA252"}
		input.Station = contract.StationView{ID: "CZUL_CTR", Role: contract.RoleCenter}
		input.OccurredAt = time.Now().UTC()
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleCenter), envelope)
		require.NoError(t, err)
	}
	report := func(n int) {
		publish(contract.Input{EventID: fmt.Sprintf("flight-1:world:%d", n), Kind: contract.InputWorldChanged,
			WorldEvent: &contract.WorldEvent{Kind: contract.WorldPositionReport}})
	}
	transcript := func(id string) {
		publish(contract.Input{EventID: id, Kind: contract.InputPilotTranscript,
			Transcript: &contract.Transcript{Text: "radio check", TurnID: id}})
	}

	transcript("turn-1") // the slow one, while the rest pile up behind it
	report(1)
	report(2)
	report(3)
	transcript("turn-2")
	report(4)
	report(5)
	publish(contract.Input{EventID: "flight-1:ended", Kind: contract.InputWorldChanged,
		WorldEvent: &contract.WorldEvent{Kind: contract.WorldSessionEnded}})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleCenter, Consumer: "console-1", ReadBlock: 20 * time.Millisecond,
	})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()

	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleCenter) == 8
	}, 5*time.Second, 20*time.Millisecond, "everything claimed behind the slow turn")
	close(role.release)
	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleCenter) == 0
	}, 5*time.Second, 20*time.Millisecond, "the skipped reports are acknowledged too")
	cancel()
	require.NoError(t, <-done)

	assert.Equal(t, []string{"turn-1", "flight-1:world:3", "turn-2", "flight-1:world:5", "flight-1:ended"}, role.seen(),
		"each run of reports decided as its newest, everything else in order")
}
