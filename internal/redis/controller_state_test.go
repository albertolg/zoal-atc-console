package redis_test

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
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func redisClients(t *testing.T) (*redisstore.Client, *redisstore.Client) {
	t.Helper()
	prefix := redistest.Prefix(t)
	first, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: prefix,
	})
	require.NoError(t, err)
	second, err := redisstore.Open(context.Background(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: prefix,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = first.Close(); _ = second.Close() })
	return first, second
}

func radioCheckInput() contract.Input {
	return contract.Input{
		EventID: "turn-1", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "flight-1", Callsign: "TEST123", ActiveFrequencyHz: 121900000},
		Station:    contract.StationView{ID: "ground", Role: contract.RoleGround, FrequencyHz: 121900000},
		Transcript: &contract.Transcript{Text: "radio check", TurnID: "turn-1"},
	}
}

func radioCheckModel() contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{RequestID: request.ID, Text: `{"intent":"radio_check","confidence":0.99,"slots":{}}`}, nil
	})
}

func TestRedisStateIsSharedAndIdempotentAcrossRuntimes(t *testing.T) {
	first, second := redisClients(t)
	module := ground.New(ground.Dependencies{Model: radioCheckModel()})
	firstRunner := atcruntime.NewRunner(redisstore.NewControllerStateStore(first), atcruntime.RunnerConfig{})
	secondRunner := atcruntime.NewRunner(redisstore.NewControllerStateStore(second), atcruntime.RunnerConfig{})

	result, err := firstRunner.Execute(context.Background(), module, radioCheckInput())
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, uint64(1), result.StateVersion)

	duplicate, err := secondRunner.Execute(context.Background(), module, radioCheckInput())
	require.NoError(t, err)
	assert.True(t, duplicate.Duplicate)
	assert.Nil(t, duplicate.Transmission)
	require.NotNil(t, duplicate.CommittedOutcome.Transmission)
	assert.Equal(t, "turn-1:tx", duplicate.CommittedOutcome.Transmission.ID)

	snapshot, err := redisstore.NewControllerStateStore(second).Load(context.Background(), atcruntime.StateRef{
		FlightID: "flight-1", Role: contract.RoleGround,
	})
	require.NoError(t, err)
	assert.Equal(t, uint64(1), snapshot.Version)
	assert.True(t, json.Valid(snapshot.Body))
}

func TestRedisCommitRejectsAStaleStateRevision(t *testing.T) {
	first, second := redisClients(t)
	a := redisstore.NewControllerStateStore(first)
	b := redisstore.NewControllerStateStore(second)
	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	body := ground.New(ground.Dependencies{}).InitialState()

	turn := atcruntime.CommittedTurn{StateVersion: 1, Outcome: contract.Outcome{NoActionReason: "test"}}
	result, err := a.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "event-a", Expected: 0, Body: body, Turn: turn,
	})
	require.NoError(t, err)
	assert.Equal(t, atcruntime.CommitApplied, result.Status)

	result, err = b.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "event-b", Expected: 0, Body: body, Turn: turn,
	})
	require.NoError(t, err)
	assert.Equal(t, atcruntime.CommitConflict, result.Status)
}

// A controller is asked far more often than it decides, and the times it
// declines must not cost anything. Two declined turns in a row leave the
// version where it was, so a third turn that was decided against that version —
// the slow one, the one with a pilot waiting on a language model — still
// commits rather than losing a race it never entered.
func TestRedisCommitLeavesTheVersionAloneForATurnThatDecidedNothing(t *testing.T) {
	first, _ := redisClients(t)
	store := redisstore.NewControllerStateStore(first)
	ref := atcruntime.StateRef{FlightID: "flight-quiet", Role: contract.RoleGround}
	body := ground.New(ground.Dependencies{}).InitialState()

	declined := atcruntime.CommittedTurn{StateVersion: 0, Outcome: contract.Outcome{NoActionReason: "nothing to do"}}
	for _, id := range []string{"world-1", "world-2"} {
		result, err := store.Commit(context.Background(), atcruntime.CommitRequest{
			Ref: ref, EventID: id, Expected: 0, Body: body, Turn: declined, Unchanged: true,
		})
		require.NoError(t, err)
		assert.Equal(t, atcruntime.CommitApplied, result.Status)
	}

	snapshot, err := store.Load(context.Background(), ref)
	require.NoError(t, err)
	assert.Equal(t, uint64(0), snapshot.Version, "declining twice consumed a version")

	decided := atcruntime.CommittedTurn{StateVersion: 1, Outcome: contract.Outcome{NoActionReason: "test"}}
	result, err := store.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "transcript-1", Expected: 0, Body: body, Turn: decided,
	})
	require.NoError(t, err)
	assert.Equal(t, atcruntime.CommitApplied, result.Status)

	// And the declined turns are still recorded, so replaying one republishes
	// the same outcome instead of running policy again.
	replayed, found, err := store.LoadTurn(context.Background(), ref, "world-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "nothing to do", replayed.Outcome.NoActionReason)
}

// The pilot's turn a role has worked through is stored with the commit, read
// back by every instance, and only ever moves forward — including on a turn
// that decided nothing, which is most of what a controller hears.
func TestRedisRemembersTheTurnARoleHasWorkedThrough(t *testing.T) {
	first, second := redisClients(t)
	a := redisstore.NewControllerStateStore(first)
	b := redisstore.NewControllerStateStore(second)
	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	body := ground.New(ground.Dependencies{}).InitialState()
	turn := atcruntime.CommittedTurn{StateVersion: 1, Outcome: contract.Outcome{NoActionReason: "test"}}

	_, err := a.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "event-a", Expected: 0, Body: body, Turn: turn, WorkedThrough: 5,
	})
	require.NoError(t, err)
	_, err = a.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "event-b", Expected: 1, Body: body, Turn: turn, Unchanged: true, WorkedThrough: 3,
	})
	require.NoError(t, err)
	snapshot, err := b.Load(context.Background(), ref)
	require.NoError(t, err)
	assert.EqualValues(t, 5, snapshot.WorkedThrough, "never backwards")

	_, err = a.Commit(context.Background(), atcruntime.CommitRequest{
		Ref: ref, EventID: "event-c", Expected: 1, Body: body, Turn: turn, Unchanged: true, WorkedThrough: 8,
	})
	require.NoError(t, err)
	snapshot, err = b.Load(context.Background(), ref)
	require.NoError(t, err)
	assert.EqualValues(t, 8, snapshot.WorkedThrough)
	assert.EqualValues(t, 1, snapshot.Version, "a turn that decided nothing keeps the version")
}

// A role that keeps its memory per position has one record at each, and "new
// flight" finds them all by asking which positions of that role hold one.
func TestEachPositionRemembersAFlightForItself(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewControllerStateStore(first), redisstore.NewControllerStateStore(second)
	commit := func(role contract.Role, station, body string) {
		t.Helper()
		result, err := a.Commit(t.Context(), atcruntime.CommitRequest{
			Ref:     atcruntime.StateRef{FlightID: "flight-1", Role: role, Station: station},
			EventID: "event-1", Body: json.RawMessage(body), Turn: atcruntime.CommittedTurn{StateVersion: 1},
		})
		require.NoError(t, err)
		require.Equal(t, atcruntime.CommitApplied, result.Status, "one position's inbox is not another's")
	}
	commit(contract.RoleCenter, "CZYZ_CTR", `{"at":"toronto"}`)
	commit(contract.RoleCenter, "CZUL_CTR", `{"at":"montreal"}`)
	commit(contract.RoleTower, "CYOW_TWR", `{"at":"ottawa"}`)
	commit(contract.RoleCenter, "", `{"at":"role-wide"}`)

	positions, err := b.Positions(t.Context(), "flight-1", contract.RoleCenter)
	require.NoError(t, err)
	assert.Equal(t, []string{"CZUL_CTR", "CZYZ_CTR"}, positions)
	positions, err = b.Positions(t.Context(), "flight-2", contract.RoleCenter)
	require.NoError(t, err)
	assert.Empty(t, positions)

	for station, body := range map[string]string{"CZYZ_CTR": `{"at":"toronto"}`, "CZUL_CTR": `{"at":"montreal"}`, "": `{"at":"role-wide"}`} {
		snapshot, err := b.Load(t.Context(), atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleCenter, Station: station})
		require.NoError(t, err)
		assert.JSONEq(t, body, string(snapshot.Body))
	}

	ttl := func(tag string) time.Duration {
		left, err := first.Raw().PTTL(t.Context(), first.Key("controller", tag, "state")).Result()
		require.NoError(t, err)
		return left
	}
	assert.LessOrEqual(t, ttl("{center:CZYZ_CTR:flight-1}"), 2*time.Hour, "a position left behind forgets")
	assert.Greater(t, ttl("{center:flight-1}"), 20*time.Hour, "the role-wide record lasts the flight")
}

// An input delivered again answers with what was decided the first time, not
// with what this console decided meanwhile, and changes nothing.
func TestACommitRepeatedAnswersWithTheFirstDecision(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewControllerStateStore(first), redisstore.NewControllerStateStore(second)
	ref := atcruntime.StateRef{FlightID: "flight-1", Role: contract.RoleGround}
	request := atcruntime.CommitRequest{
		Ref: ref, EventID: "event-1", Body: json.RawMessage(`{"n":1}`),
		Turn: atcruntime.CommittedTurn{StateVersion: 1, Outcome: contract.Outcome{NoActionReason: "first"}},
	}
	_, err := a.Commit(t.Context(), request)
	require.NoError(t, err)

	request.Body = json.RawMessage(`{"n":2}`)
	request.Turn.Outcome.NoActionReason = "second"
	result, err := b.Commit(t.Context(), request)
	require.NoError(t, err)
	assert.Equal(t, atcruntime.CommitDuplicate, result.Status)
	assert.Equal(t, "first", result.Turn.Outcome.NoActionReason)
	snapshot, err := b.Load(t.Context(), ref)
	require.NoError(t, err)
	assert.EqualValues(t, 1, snapshot.Version)
	assert.JSONEq(t, `{"n":1}`, string(snapshot.Body))
}
