package runtime_test

import (
	"context"
	"encoding/json"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

func atPosition(eventID, station string) contract.Input {
	input := radioCheckInput()
	input.EventID = eventID
	input.Transcript.TurnID = eventID
	input.Station.ID = station
	input.OccurredAt = time.Now().UTC()
	return input
}

// Two positions of one role are two people: each keeps its own memory of the
// flight (docs/architecture/positions.md).
func TestEachPositionKeepsItsOwnMemoryOfAFlight(t *testing.T) {
	stateClient, _ := redisClients(t)
	store := redisstore.NewControllerStateStore(stateClient)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{Positional: []contract.Role{contract.RoleGround}}))
	require.NoError(t, err)

	_, err = host.Execute(context.Background(), atPosition("turn-1", "CYYZ_GND_SOUTH"))
	require.NoError(t, err)
	_, err = host.Execute(context.Background(), atPosition("turn-2", "CYYZ_GND_NORTH"))
	require.NoError(t, err)

	south, err := store.Load(context.Background(), atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround, Station: "CYYZ_GND_SOUTH"})
	require.NoError(t, err)
	north, err := store.Load(context.Background(), atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround, Station: "CYYZ_GND_NORTH"})
	require.NoError(t, err)
	shared, err := store.Load(context.Background(), atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround})
	require.NoError(t, err)
	assert.Equal(t, uint64(1), south.Version, "one turn heard by South")
	assert.Equal(t, uint64(1), north.Version, "and one by North, not two by one record")
	assert.Zero(t, shared.Version, "the role-wide record is not written")

	positions, err := host.Positions(context.Background(), "flight-1", contract.RoleGround)
	require.NoError(t, err)
	sort.Strings(positions)
	assert.Equal(t, []string{"CYYZ_GND_NORTH", "CYYZ_GND_SOUTH"}, positions)

	ttl, err := stateClient.Raw().TTL(context.Background(),
		stateClient.Key("controller", "{ground:CYYZ_GND_SOUTH:flight-1}", "state")).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, time.Duration(0))
	assert.LessOrEqual(t, ttl, 2*time.Hour, "a position forgets an idle flight after two hours")
}

// A role not switched over keeps the role-wide record, as before.
func TestARoleNotSwitchedOverKeepsOneRecord(t *testing.T) {
	stateClient, _ := redisClients(t)
	store := redisstore.NewControllerStateStore(stateClient)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{}))
	require.NoError(t, err)

	_, err = host.Execute(context.Background(), atPosition("turn-1", "CYYZ_GND_SOUTH"))
	require.NoError(t, err)
	_, err = host.Execute(context.Background(), atPosition("turn-2", "CYYZ_GND_NORTH"))
	require.NoError(t, err)

	shared, err := store.Load(context.Background(), atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround})
	require.NoError(t, err)
	assert.Equal(t, uint64(2), shared.Version)
}

// "New flight" is addressed to no position, and reaches every position holding
// a record of the flight, and the role-wide record from before the switch.
func TestANewFlightReachesEveryPositionHoldingTheFlight(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	store := redisstore.NewControllerStateStore(stateClient)
	registry, err := atcruntime.NewRegistry(ground.New(ground.Dependencies{Model: radioCheckModel(nil)}))
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(store, atcruntime.RunnerConfig{Positional: []contract.Role{contract.RoleGround}}))
	require.NoError(t, err)
	for i, station := range []string{"CYYZ_GND_SOUTH", "CYYZ_GND_NORTH"} {
		_, err = host.Execute(context.Background(), atPosition("turn-"+string(rune('1'+i)), station))
		require.NoError(t, err)
	}

	streams := redisstore.NewStreams(streamClient)
	outcomeStream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
	require.NoError(t, streams.EnsureGroup(context.Background(), outcomeStream, "test-readers"))
	ended := contract.Input{
		EventID: "ended-1", Kind: contract.InputWorldChanged,
		Flight:     contract.FlightView{ID: "flight-1"},
		Station:    contract.StationView{Role: contract.RoleGround},
		OccurredAt: time.Now().UTC(),
		WorldEvent: &contract.WorldEvent{Kind: contract.WorldSessionEnded, Detail: "pilot_ended"},
	}
	envelope, err := atcruntime.NewControllerInputEnvelope(ended)
	require.NoError(t, err)
	_, err = streams.Publish(context.Background(), atcruntime.ControllerInputStream(contract.RoleGround), envelope)
	require.NoError(t, err)

	worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
		Role: contract.RoleGround, Consumer: "test", ReadBlock: 10 * time.Millisecond, ClaimIdle: time.Minute,
	})
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.Run(ctx) }()
	deliveries, err := streams.ReadNew(context.Background(), outcomeStream, "test-readers", "reader", 3, 2*time.Second)
	require.NoError(t, err)
	for len(deliveries) < 3 {
		more, err := streams.ReadNew(context.Background(), outcomeStream, "test-readers", "reader", 3, 2*time.Second)
		require.NoError(t, err)
		require.NotEmpty(t, more, "an outcome for every position and the role-wide record")
		deliveries = append(deliveries, more...)
	}
	cancel()
	require.NoError(t, <-done)

	var ids, stations []string
	for _, delivery := range deliveries {
		ids = append(ids, delivery.Event.ID)
		var output atcruntime.OutcomeEvent
		require.NoError(t, json.Unmarshal(delivery.Event.Payload, &output))
		stations = append(stations, output.StationID)
	}
	sort.Strings(ids)
	sort.Strings(stations)
	assert.Equal(t, []string{"ended-1:outcome", "ended-1@CYYZ_GND_NORTH:outcome", "ended-1@CYYZ_GND_SOUTH:outcome"}, ids)
	assert.Equal(t, []string{"", "CYYZ_GND_NORTH", "CYYZ_GND_SOUTH"}, stations)
}
