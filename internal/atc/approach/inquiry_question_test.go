package approach_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// answering is a model whose answer desk picks the given facts.
func answering(keys ...string) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		body, _ := json.Marshal(map[string]any{"facts": keys, "unable": "", "confidence": 0.9})
		if len(keys) == 0 {
			body, _ = json.Marshal(map[string]any{"facts": []string{}, "unable": "holding", "confidence": 0.9})
		}
		return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: string(body),
			Provider: "test", Model: "test"}, nil
	})
}

func askedInWords(t *testing.T, model contract.LanguageModel, question string) contract.InquiryAnswer {
	t.Helper()
	field := cyow
	field.Procedures = []contract.Procedure{ils08R}
	h, err := scenario.New(approach.New(approach.Dependencies{
		Model: model, Stations: stations(), Weather: vfr(),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "08R"}, true, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL", FrequencyHz: approachChannel})
	h.Tune(132_450_000)
	body, err := json.Marshal(contract.Inquiry{ID: "turn-9:call:1", Topic: contract.InquiryQuestion, Question: question})
	require.NoError(t, err)
	result, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: contract.CoordinationInquiry, From: contract.RoleCenter, To: contract.RoleApproach,
		FromStation: "CZYZ_CTR", Payload: body})
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, result.Events, "answering takes nothing on")
	require.Len(t, result.Coordination, 1)
	answer, readable := (&contract.CoordinationEvent{Kind: result.Coordination[0].Kind, Payload: result.Coordination[0].Payload}).InquiryAnswer()
	require.True(t, readable)
	assert.Equal(t, "turn-9:call:1", answer.ID)
	return answer
}

// A question in words is answered through this position's own answer desk,
// with the facts it chose, as values.
func TestApproachAnswersAQuestionInWordsWithItsOwnFacts(t *testing.T) {
	answer := askedInWords(t, answering("landing_runway"), "which runway should arrivals plan on?")
	assert.True(t, answer.Known)
	assert.Equal(t, []string{"landing_runway: expect 08R, the runway in use"}, answer.Facts)
}

// A question it holds nothing for is an honest "not known".
func TestApproachSaysWhatItDoesNotHold(t *testing.T) {
	answer := askedInWords(t, answering(), "any holding expected for arrivals?")
	assert.False(t, answer.Known)
	assert.Empty(t, answer.Facts)
}
