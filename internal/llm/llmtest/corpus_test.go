package llmtest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
)

// scripted answers each prompt with the words written for it, and fails one it
// has none for.
type scripted struct {
	llm.Backend
	answers map[string]string
}

func (s *scripted) Name() string { return "scripted" }

func (s *scripted) Generate(_ context.Context, _ contract.ModelTask, prompt string) (llm.ProviderResult, error) {
	answer, written := s.answers[prompt]
	if !written {
		return llm.ProviderResult{}, errors.New("nothing written for this prompt")
	}
	return llm.ProviderResult{Text: answer, Model: "script-1"}, nil
}

func TestAJudgeKeepsTheReadingApartFromWhatWasAskedAfterIt(t *testing.T) {
	judge := NewJudge(&scripted{answers: map[string]string{"heard": "a check in", "read back": "correct"}})

	response, err := judge.Invoke(context.Background(), contract.ModelRequest{
		ID: "r-1", Task: contract.ModelTaskJudge, Prompt: "heard",
	})
	require.NoError(t, err)
	assert.Equal(t, "r-1", response.RequestID)
	assert.Equal(t, contract.ModelTaskJudge, response.Task)
	assert.Equal(t, "a check in", response.Text)
	assert.Equal(t, "scripted", response.Provider)
	assert.Equal(t, "script-1", response.Model)

	_, err = judge.Invoke(context.Background(), contract.ModelRequest{Task: contract.ModelTaskAnswer, Prompt: "read back"})
	require.NoError(t, err)
	assert.Equal(t, "correct", judge.Last())
	assert.Equal(t, "a check in", judge.Judgement())

	_, err = judge.Invoke(context.Background(), contract.ModelRequest{Task: contract.ModelTaskJudge, Prompt: "unwritten"})
	require.Error(t, err)
	assert.Equal(t, "a check in", judge.Judgement(), "a failed call has no words of its own")
	assert.Contains(t, judge.Spent(), "3 calls")
}

func TestAJudgementIssueIsReadOffTheRolesOwnEvent(t *testing.T) {
	events := []contract.DomainEvent{
		{Kind: "seat.other", Payload: json.RawMessage(`{"judgementIssue":"not this one"}`)},
		{Kind: "seat.turn", Payload: json.RawMessage(`{"judgementIssue":"no JSON in the answer"}`)},
	}
	assert.Equal(t, "no JSON in the answer", JudgementIssue(events, "seat.turn"))
	assert.Empty(t, JudgementIssue(events, "seat.absent"))
}

type identified struct {
	Utterance
	Identified bool
}

func TestACorpusPutsEveryUtteranceToTheRoleOnEveryPass(t *testing.T) {
	var turns, checked []string
	corpus := Corpus[*identified]{
		Version: "corpus-v1", Prompt: "prompt-v1", Passes: 2, TurnObserved: "seat.turn",
		Utterances: []*identified{
			{Name: "check in", Says: "with you", Want: "check_in"},
			{Name: "lower", Identified: true, Says: "request lower, field in sight", Want: "descent", Also: []string{"field"}},
		},
		Hear: func(_ *testing.T, _ *Judge, said *identified) Heard {
			turns = append(turns, said.Says)
			return Heard{Intent: said.Want, Also: said.Also,
				Outcome: contract.Outcome{Transmission: &contract.Transmission{Text: "roger"}}}
		},
		Check: func(_ *testing.T, _ *Judge, said *identified) {
			if said.Identified {
				checked = append(checked, said.Name)
			}
		},
	}
	corpus.run(t, NewJudge(&scripted{}), "scripted")
	assert.Equal(t, []string{"with you", "request lower, field in sight", "with you", "request lower, field in sight"}, turns)
	assert.Equal(t, []string{"lower", "lower"}, checked)
}
