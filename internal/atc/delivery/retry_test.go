package delivery_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// An answer that could not be read at all is a provider that did not answer.
//
// The configured model does this on roughly one call in seventy: not an error,
// not a judgement, just text with no JSON object in it. Rare enough to look
// like nothing, often enough to land on a mayday — and every unreadable turn
// becomes "say again", so that is what a pilot with smoke in the cockpit gets.

// stumbling is a provider whose answers are given in order, however unreadable.
type stumbling struct {
	answers []string
	asked   []string
}

func (s *stumbling) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if reply, answered := answerReadback(request, readBackCorrectly()); answered {
		return reply, nil
	}
	s.asked = append(s.asked, request.ID)
	if len(s.asked) > len(s.answers) {
		return contract.ModelResponse{}, assert.AnError
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: s.answers[len(s.asked)-1],
	}, nil
}

func TestAnUnreadableAnswerIsAskedAgain(t *testing.T) {
	good, err := json.Marshal(actsOf(judgementStub{
		Intent: "distress", Confidence: 0.97, Slots: map[string]string{"problem": "smoke"},
	}))
	require.NoError(t, err)
	model := &stumbling{answers: []string{"I'm sorry, I can't help with that.", string(good)}}

	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "mayday mayday mayday, smoke in the cockpit")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryEmergencyAssistance, result.Transmission.Category)
	require.Len(t, model.asked, 2)
	assert.NotEqual(t, model.asked[0], model.asked[1],
		"the second ask needs an id of its own, or a shared completion cache "+
			"hands back the same unreadable text")
}

// Twice is the bound. A second unreadable answer is a model that is not going
// to produce one, and the safe outcome is what a controller says then.
func TestTwoUnreadableAnswersBecomeSayAgain(t *testing.T) {
	model := &stumbling{answers: []string{"nope", "still nope"}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "IFR to CYYZ, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Len(t, model.asked, 2, "asked twice and no more")
	assert.Nil(t, deliveryState(t, h).Clearance)
}

// A provider that errored is a timeout or an outage, which internal/llm
// already bounds. Asking it again here would be retrying somebody else's retry.
func TestAProviderErrorIsNotAskedAgain(t *testing.T) {
	model := &stumbling{}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "IFR to CYYZ")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Len(t, model.asked, 1)
}

// A model asked to reason about a hard case will occasionally think out loud:
// prose, a candidate answer, a correction, a second candidate. Everything from
// the first brace to the last is then several objects and some English, and
// parses as nothing — so the first complete object is what is read.
func TestAJudgementWrappedInThinkingOutLoudIsStillRead(t *testing.T) {
	model := &stumbling{answers: []string{
		"```json\n{\"intent\":\"cancel\",\"confidence\":0.95,\"slots\":{}}\n```\n\n" +
			"*Correction: on reflection this might be a readback.*\n\n" +
			"```json\n{\"intent\":\"readback\",\"confidence\":0.9,\"slots:{}}\n```",
	}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "no clearance to cancel",
		"the first complete object is the answer; the second is malformed prose")
	assert.Len(t, model.asked, 1, "a readable answer is not asked again")
}

// Prose with a stray closing brace and no object in it is still not a
// judgement. Nothing here repairs anything.
func TestProseWithNoObjectIsStillUnreadable(t *testing.T) {
	model := &stumbling{answers: []string{"I think} that is a readback", "also not json"}}
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(), Plans: nothingFiled(),
	})

	result, err := h.Pilot(context.Background(), "cancel IFR")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
}
