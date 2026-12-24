package answer_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var nextSteps = []answer.Option{
	{Key: "tower_handles_it", Detail: "takeoff is Tower's"},
	{Key: "request_taxi", Detail: "ask for taxi first"},
	{Key: "nobody_has_it", Detail: "nobody has it"},
}

func explain(t *testing.T, model contract.LanguageModel, situation answer.Situation) answer.Explanation {
	t.Helper()
	found, err := answer.Explain(context.Background(), answer.ExplainRequest{
		Model: model, Role: contract.RoleGround, Options: nextSteps,
		Said: "can we go now", Wanted: "a takeoff", Situation: situation, ID: "turn-1:ground:explain:3",
	})
	require.NoError(t, err)
	return found
}

func TestTheExplanationIsAKeyTheRoleOffered(t *testing.T) {
	var seen contract.ModelRequest
	found := explain(t, replies(`{"option":"tower_handles_it","confidence":0.9}`, &seen), answer.Situation{})
	assert.Equal(t, "tower_handles_it", found.Key)
	assert.Equal(t, contract.ModelTaskExplain, seen.Task)
	assert.Equal(t, answer.ExplainPromptVersion, seen.PromptVersion)
	assert.Equal(t, "turn-1:ground:explain:3", seen.ID)
}

// Every way of not knowing is no explanation, and the role says what it said
// before this existed.
func TestEveryWayOfNotExplainingIsNoKey(t *testing.T) {
	for name, model := range map[string]contract.LanguageModel{
		"an invented key": replies(`{"option":"cleared_for_takeoff","confidence":0.95}`, nil),
		"below the gate":  replies(`{"option":"tower_handles_it","confidence":0.4}`, nil),
		"out of range":    replies(`{"option":"tower_handles_it","confidence":7}`, nil),
		"prose":           replies(`tell them to contact tower`, nil),
		"an extra field":  replies(`{"option":"tower_handles_it","confidence":0.9,"say":"contact tower"}`, nil),
		"a failed provider": contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			return contract.ModelResponse{}, errors.New("timed out")
		}),
	} {
		assert.Empty(t, explain(t, model, answer.Situation{}).Key, name)
	}
}

func TestTheModelSeesTheFlightAroundTheRequest(t *testing.T) {
	var seen contract.ModelRequest
	explain(t, replies(`{"option":"request_taxi","confidence":0.9}`, &seen), answer.Situation{
		Ownship: &contract.AircraftState{LatitudeDeg: 43.677, LongitudeDeg: -79.631,
			AltitudeFtMSL: 569, OnGround: true, SquawkCode: 4231},
		Plan: &contract.FlightPlan{Origin: "CYYZ", Destination: "KLAX", Route: "HABBS7 DUNKS", CruiseAltitudeFt: 36000},
		Recent: []contract.Exchange{
			{Pilot: "ground, AC21 at gate 142", Controller: "AC21, Toronto Ground", By: contract.RoleGround},
		},
	})
	prompt := seen.Prompt
	document := prompt[strings.LastIndex(prompt, "\n")+1:]
	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(document), &decoded), "the situation goes in as JSON")

	assert.Equal(t, "can we go now", decoded["pilot_said"])
	assert.Equal(t, "a takeoff", decoded["what_they_wanted"])
	aircraft := decoded["aircraft"].(map[string]any)
	assert.Equal(t, true, aircraft["on_ground"])
	assert.Equal(t, 600.0, aircraft["altitude_ft_msl"], "rounded so a tick is not a new prompt")
	assert.Equal(t, "4231", aircraft["squawk"])
	plan := decoded["flight_plan"].(map[string]any)
	assert.Equal(t, "KLAX", plan["destination"])
	assert.Equal(t, "HABBS7 DUNKS", plan["route"])
	recent := decoded["recent_exchanges"].([]any)
	require.Len(t, recent, 1)
	assert.Equal(t, "AC21, Toronto Ground", recent[0].(map[string]any)["atc"])
	options := decoded["options"].([]any)
	require.Len(t, options, 3)
	assert.Equal(t, "tower_handles_it", options[0].(map[string]any)["key"], "in the role's order")
}

// The exchange the question was asked in is the transmission being explained,
// and the three before it are what the model sees.
func TestSituateShowsTheThreeExchangesBeforeTheQuestion(t *testing.T) {
	var asked int
	exchanges := contract.ExchangesFunc(func(_ context.Context, flight string, count int) ([]contract.Exchange, error) {
		asked = count
		assert.Equal(t, "f1", flight)
		return []contract.Exchange{
			{TurnID: "t1", Pilot: "one"}, {TurnID: "t2", Pilot: "two"},
			{TurnID: "t3", Pilot: "three"}, {TurnID: "t4", Pilot: "four"},
			{TurnID: "asked", Pilot: "can we go now", Controller: "stand by"},
		}[5-count:], nil
	})
	input := transmission("x")
	input.World.Ownship = contract.AircraftState{LatitudeDeg: 1, LongitudeDeg: 1}
	situation := answer.Situate(context.Background(), input,
		answer.Question{TurnID: "asked"}, nil, exchanges)
	assert.Equal(t, 4, asked)
	require.Len(t, situation.Recent, 3)
	assert.Equal(t, "two", situation.Recent[0].Pilot)
	assert.Equal(t, "four", situation.Recent[2].Pilot)
	assert.NotNil(t, situation.Ownship)
	assert.Nil(t, situation.Plan, "no plan port is no plan")
}

func TestSituateLeavesOutWhatItCouldNotRead(t *testing.T) {
	plans := contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{}, false, errors.New("redis down")
	})
	exchanges := contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
		return nil, errors.New("redis down")
	})
	situation := answer.Situate(context.Background(), transmission("x"), answer.Question{}, plans, exchanges)
	assert.Nil(t, situation.Ownship, "a record never filled is no aircraft, not one at 0,0")
	assert.Nil(t, situation.Plan)
	assert.Empty(t, situation.Recent)
}

// The question remembers which turn asked it, and the record of how it ended
// carries the step the pilot was told.
func TestTheDeskRemembersTheTurnAndRecordsTheStep(t *testing.T) {
	desk := answer.Desk{
		Role: contract.RoleGround, Unplaced: "ground.unplaced", Prepared: "ground.prepared",
		Deferred: "ground.deferred", Retired: "ground.retired", Answered: "ground.answered",
		Elsewhere: "ground.elsewhere", Unanswered: "ground.unanswered",
		AnswerDue: "ground.answer_due", TimerID: "ground:answer",
	}
	var rec contract.Recorder
	input := transmission("can we go now")
	input.OccurredAt = time.Now()
	standing, _ := desk.Unplaceable(&rec, input, func() int { return 1 })
	require.Equal(t, answer.StandBy, standing)

	var asked *answer.Question
	for _, event := range rec.Events {
		applied, err := desk.Apply(&asked, event)
		require.NoError(t, err)
		require.True(t, applied)
	}
	require.NotNil(t, asked)
	assert.Equal(t, "turn-1", asked.TurnID)

	key := desk.Explain(context.Background(), replies(`{"option":"request_taxi","confidence":0.9}`, nil),
		nextSteps, answer.Situation{}, input, *asked, "a takeoff", 2)
	assert.Equal(t, "request_taxi", key)
	reply := desk.Explained("a takeoff", key, "AC21, unable, request taxi.")
	assert.Equal(t, "ground.elsewhere", reply.Kind)
	assert.JSONEq(t, `{"reason":"a takeoff","option":"request_taxi"}`, string(reply.Payload))
}
