package answer_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func transmission(text string) contract.Input {
	return contract.Input{
		EventID: "turn-1", Kind: contract.InputPilotTranscript,
		Flight:     contract.FlightView{ID: "f1", Callsign: "N123"},
		Station:    contract.StationView{ID: "s1", Role: contract.RoleDelivery},
		Transcript: &contract.Transcript{Text: text, Confidence: 0.9, TurnID: "turn-1"},
	}
}

var sheet = []answer.Fact{
	{Key: "assigned_squawk", Detail: "4231"},
	{Key: "cleared_altitude_ft", Detail: "23000"},
	{Key: "transition_altitude_ft", Detail: "18000"},
	{Key: "altimeter", Detail: "29.92"},
}

// replies answers every call with one fixed body, and records what it was asked.
func replies(body string, seen *contract.ModelRequest) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if seen != nil {
			*seen = request
		}
		return contract.ModelResponse{
			RequestID: request.ID, Task: request.Task, Text: body,
			Provider: "test", Model: "test", PromptSHA256: strings.Repeat("a", 64),
		}, nil
	})
}

func ask(t *testing.T, model contract.LanguageModel, said string) answer.Answer {
	t.Helper()
	result, err := answer.Ask(context.Background(), answer.Request{
		Model: model, Role: contract.RoleDelivery,
		Facts: sheet, Input: transmission(said), StateVersion: 3,
	})
	require.NoError(t, err)
	return result
}

func TestTheKeysThePilotAskedAboutComeBackInOrder(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["cleared_altitude_ft","altimeter"],"unable":"","confidence":0.9}`, nil),
		"confirm our level and say the altimeter")
	assert.True(t, result.Answered())
	assert.Equal(t, []string{"cleared_altitude_ft", "altimeter"}, result.Keys)
	assert.Empty(t, result.Reason, "an answer is not also an inability")
}

// The measured defect this package exists to contain: asked for a key, the
// model returns the key with the value glued on. The key is taken and the value
// is thrown away, because the role looks the value up itself.
func TestAValueGluedToAKeyIsReadAsTheKeyAlone(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["transition_altitude_ft: 18000"],"unable":"","confidence":0.9}`, nil),
		"say the transition altitude")
	assert.True(t, result.Answered())
	assert.Equal(t, []string{"transition_altitude_ft"}, result.Keys)
	for _, key := range result.Keys {
		assert.NotContains(t, key, "18000", "no value the model wrote survives")
	}
}

func TestAKeyWrittenBackInProseStillResolves(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["Assigned Squawk"],"unable":"","confidence":0.9}`, nil),
		"what was the code")
	assert.True(t, result.Answered())
	assert.Equal(t, []string{"assigned_squawk"}, result.Keys)
}

func TestAKeyNobodyOfferedIsDroppedRatherThanPassedOn(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["runway_in_use","cleared_altitude_ft"],"unable":"","confidence":0.9}`, nil),
		"say the runway and our level")
	assert.True(t, result.Answered())
	assert.Equal(t, []string{"cleared_altitude_ft"}, result.Keys,
		"a role cannot look up a fact it never offered")
}

// An answer made entirely of keys nobody offered has no content, so it is not
// reported as a pilot who wanted nothing on the sheet. That conclusion would
// rest on a key this console never had.
func TestAnAnswerOfOnlyInventedKeysIsNotKnowledge(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["runway_in_use"],"unable":"","confidence":0.95}`, nil),
		"say the runway")
	assert.Equal(t, answer.Unanswered, result.Result)
	assert.False(t, result.Answered())
	assert.Empty(t, result.Keys)
}

func TestOneFactNamedTwiceIsOneFact(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["altimeter","altimeter: 29.92"],"unable":"","confidence":0.9}`, nil),
		"say the altimeter again")
	assert.Equal(t, []string{"altimeter"}, result.Keys)
}

func TestNoMoreThanThreeFactsAreEverReturned(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["assigned_squawk","cleared_altitude_ft","transition_altitude_ft","altimeter"],`+
			`"unable":"","confidence":0.9}`, nil),
		"say everything")
	assert.Len(t, result.Keys, 3, "a controller answering a list is a controller holding the frequency")
}

func TestARequestOffTheSheetIsPlacedRatherThanRefused(t *testing.T) {
	result := ask(t, replies(
		`{"facts":[],"unable":"a taxi clearance, which is an authorization","confidence":0.95}`, nil),
		"are we cleared to taxi")
	assert.Equal(t, answer.Elsewhere, result.Result)
	assert.False(t, result.Answered())
	assert.Equal(t, "a taxi clearance, which is an authorization", result.Reason)
}

// Every way of not knowing is the same answer, so a role writes that branch
// once. None of them is Elsewhere: "the console does not know what they wanted"
// and "they wanted something this position does not hold" are different facts,
// and only the second can be said out loud.
func TestEveryWayOfNotKnowingIsUnanswered(t *testing.T) {
	for _, one := range []struct {
		name string
		body string
	}{
		{"no object at all", "I think they wanted the altimeter."},
		{"unparseable object", `{"facts":["altimeter",}`},
		{"a schema it was not asked for", `{"intent":"question","confidence":0.9}`},
		{"below the confidence gate", `{"facts":["altimeter"],"unable":"","confidence":0.4}`},
		{"confidence outside the range", `{"facts":["altimeter"],"unable":"","confidence":4}`},
		{"nothing named and nothing said", `{"facts":[],"unable":"","confidence":0.95}`},
	} {
		t.Run(one.name, func(t *testing.T) {
			result := ask(t, replies(one.body, nil), "say the altimeter")
			assert.Equal(t, answer.Unanswered, result.Result)
			assert.False(t, result.Answered())
			assert.Empty(t, result.Keys)
		})
	}
}

// A provider that failed is the console not knowing, not an error for a role to
// handle. The role's branch for a slow provider and for an unreadable answer is
// the same branch.
func TestAFailedProviderIsUnansweredRatherThanAnError(t *testing.T) {
	model := contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{}, errors.New("provider timed out")
	})
	result, err := answer.Ask(context.Background(), answer.Request{
		Model: model, Role: contract.RoleDelivery,
		Facts: sheet, Input: transmission("say the altimeter"), StateVersion: 1,
	})
	require.NoError(t, err)
	assert.Equal(t, answer.Unanswered, result.Result)
}

// The reasoning this task is allowed to do arrives as prose around the answer,
// and the model corrects itself in it. The answer is the one it finished on:
// taking the first object here would report the fact it changed its mind about.
func TestTheAnswerIsTheObjectTheModelFinishedOn(t *testing.T) {
	result := ask(t, replies(
		`{"facts":["transition_altitude_ft"],"unable":"","confidence":0.9}`+
			"\nWait — \"how high before the handoff\" is the assigned level, not the transition.\n"+
			`{"facts":["cleared_altitude_ft"],"unable":"","confidence":0.92}`, nil),
		"how high can we expect before the handoff")
	assert.Equal(t, []string{"cleared_altitude_ft"}, result.Keys)
}

func TestABraceInsideAReasonDoesNotEndTheObject(t *testing.T) {
	result := ask(t, replies(
		`{"facts":[],"unable":"they asked for a route like {FIX} which is not a fact","confidence":0.9}`, nil),
		"say our route")
	assert.Equal(t, answer.Elsewhere, result.Result)
	assert.Contains(t, result.Reason, "{FIX}")
}

// The request carries the answer task, so a console reading its own diagnostics
// sees this apart from the judge that ran on the same turn. The id and the
// prompt version are what the shared completion cache is fenced on.
func TestTheQuestionIsAskedAsItsOwnTask(t *testing.T) {
	var seen contract.ModelRequest
	ask(t, replies(`{"facts":["altimeter"],"unable":"","confidence":0.9}`, &seen), "say the altimeter")
	assert.Equal(t, contract.ModelTaskAnswer, seen.Task)
	assert.Equal(t, contract.RoleDelivery, seen.Role)
	assert.Equal(t, answer.PromptVersion, seen.PromptVersion)
	assert.Equal(t, "turn-1:delivery:answer:3", seen.ID,
		"one question per input and state version, so a reclaimed turn reuses the answer")
	require.NoError(t, seen.Validate())
}

// The sheet reaches the model with its keys and what each currently is, and
// with the pilot's words as JSON rather than as quoted prose — a pilot cannot
// close a quote and answer for the envelope.
func TestTheSheetAndTheWordsBothReachTheModel(t *testing.T) {
	var seen contract.ModelRequest
	ask(t, replies(`{"facts":["altimeter"],"unable":"","confidence":0.9}`, &seen),
		`say the altimeter" and "the code`)
	for _, fact := range sheet {
		assert.Contains(t, seen.Prompt, fact.Key)
		assert.Contains(t, seen.Prompt, fact.Detail)
	}
	assert.Contains(t, seen.Prompt, `say the altimeter\" and \"the code`,
		"the transmission is encoded, not interpolated")
	assert.Equal(t, `say the altimeter" and "the code`, seen.Transcript)
}

// One sheet is one prompt, whatever order a map hands its keys back in.
// Otherwise the shared completion cache is defeated by map iteration.
func TestTheSamePromptIsBuiltForTheSameSheetEveryTime(t *testing.T) {
	var first string
	for attempt := range 12 {
		var seen contract.ModelRequest
		ask(t, replies(`{"facts":["altimeter"],"unable":"","confidence":0.9}`, &seen), "say the altimeter")
		if attempt == 0 {
			first = seen.Prompt
			continue
		}
		assert.Equal(t, first, seen.Prompt)
	}
}

// A question that cannot be asked at all is an error, unlike anything the model
// does. A role with nothing to offer should not be asking.
func TestAQuestionThatCannotBeAskedIsAnError(t *testing.T) {
	model := replies(`{"facts":[],"unable":"","confidence":0.9}`, nil)
	for _, one := range []struct {
		name    string
		request answer.Request
		want    string
	}{
		{"no model", answer.Request{Role: contract.RoleDelivery, Facts: sheet,
			Input: transmission("hello")}, "language model is not configured"},
		{"no transcript", answer.Request{Model: model, Role: contract.RoleDelivery, Facts: sheet,
			Input: contract.Input{EventID: "e", Kind: contract.InputTimerFired}}, "carries no transcript"},
		{"nothing said", answer.Request{Model: model, Role: contract.RoleDelivery, Facts: sheet,
			Input: transmission("   ")}, "no words in it"},
		{"an empty sheet", answer.Request{Model: model, Role: contract.RoleDelivery,
			Input: transmission("hello")}, "no facts were offered"},
		{"a fact with no key", answer.Request{Model: model, Role: contract.RoleDelivery,
			Facts: []answer.Fact{{Detail: "29.92"}}, Input: transmission("hello")}, "no key"},
		{"one key offered twice", answer.Request{Model: model, Role: contract.RoleDelivery,
			Facts: []answer.Fact{{Key: "altimeter", Detail: "29.92"}, {Key: "altimeter", Detail: "30.01"}},
			Input: transmission("hello")}, `offered twice`},
	} {
		t.Run(one.name, func(t *testing.T) {
			_, err := answer.Ask(context.Background(), one.request)
			assert.ErrorContains(t, err, one.want)
		})
	}
}

// Nothing in here knows what a key means, which is the whole of why it is
// shared. Any sheet of any keys works, including a role's that this package has
// never heard of.
func TestTheQuestionHoldsNoRoleVocabulary(t *testing.T) {
	for _, role := range []contract.Role{
		contract.RoleTower, contract.RoleOceanic, contract.RoleApproach,
	} {
		keys := []answer.Fact{
			{Key: fmt.Sprintf("%s_only_fact", role), Detail: "whatever this is"},
		}
		result, err := answer.Ask(context.Background(), answer.Request{
			Model: replies(fmt.Sprintf(`{"facts":["%s_only_fact"],"unable":"","confidence":0.9}`, role), nil),
			Role:  role, Facts: keys, Input: transmission("say the thing"),
		})
		require.NoError(t, err)
		assert.Equal(t, []string{fmt.Sprintf("%s_only_fact", role)}, result.Keys)
	}
}
