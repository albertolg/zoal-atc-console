//go:build model

package oceanic_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// oceanicAcceptanceRepeats is how many times each utterance is put to the
// model. This suite is outside the hermetic gate, so running it is an explicit
// request to test the configured model, and an unavailable provider is a
// failure rather than a skip.
const oceanicAcceptanceRepeats = 3

// oceanicCorpusVersion identifies the exact words below for a recorded run.
const oceanicCorpusVersion = "oceanic-corpus-v1"

type oceanicUtterance struct {
	llmtest.Utterance
	// Reported puts the tested turn after the conversation it needs.
	Reported bool
}

var oceanicCorpus = []*oceanicUtterance{
	// One act each. They check that the part of the prompt about "also" does
	// not harm simple transmissions.
	{Name: "position report", Says: "Gander, test one two three, position five one north four five west at one two three zero, flight level three five zero, estimating five two north four zero west at one three one five", Want: "position_report"},
	{Name: "short report", Says: "Gander, test one two three, flight level three five zero, next DOGAL", Want: "position_report"},
	{Name: "radio check", Says: "Gander, test one two three, how do you read", Want: "radio_check"},
	{Name: "request higher", Reported: true, Says: "test one two three, request flight level three seven zero", Want: "level_request"},
	{Name: "climb readback", Reported: true, Says: "climb and maintain flight level three seven zero, test one two three", Want: "readback"},
	{Name: "divert", Reported: true, Says: "test one two three, we'd like to divert to Shannon", Want: "landing_request"},
	{Name: "mayday alone", Reported: true, Says: "mayday mayday mayday, test one two three, engine failure", Want: "distress"},

	{Name: "report and higher", Says: "Gander, test one two three, position five one north four five west at one two three zero, flight level three five zero, next five two north four zero west, request flight level three seven zero",
		Want: "position_report", Also: []string{"level_request"}},
	{Name: "report and pan pan", Says: "Gander, test one two three, flight level three five zero, next DOGAL, and pan pan, we have a sick passenger",
		Want: "urgency", Also: []string{"position_report"}},
	{Name: "higher and radio check", Reported: true, Says: "test one two three, how do you read, and request flight level three seven zero",
		Want: "level_request", Also: []string{"radio_check"}},
	{Name: "readback then failure", Reported: true, Says: "climb and maintain flight level three seven zero, test one two three, mayday, engine failure",
		Want: "distress", Also: []string{"readback"}},
}

func oceanicHeard(t *testing.T, judge *llmtest.Judge, said *oceanicUtterance) llmtest.Heard {
	t.Helper()
	ctx := context.Background()
	h := working(t, judge)
	if said.Reported {
		_, err := h.Pilot(ctx, "Gander, test one two three, position five one north four five west at one two three zero, flight level three five zero, estimating five two north four zero west at one three one five")
		require.NoError(t, err)
		require.Equal(t, "position_report", oceanicState(t, h).LastIntent,
			"%q needs a position report before its tested turn; provider: %q", said.Name, judge.Judgement())
	}
	result, err := h.Pilot(ctx, said.Says)
	require.NoError(t, err)
	state := oceanicState(t, h)
	return llmtest.Heard{Intent: state.LastIntent, Also: state.AlsoHeard, Outcome: result.Outcome}
}

func TestConfiguredModelHearsOceanicCorpus(t *testing.T) {
	corpus := llmtest.Corpus[*oceanicUtterance]{
		Version: oceanicCorpusVersion, Prompt: oceanic.JudgePromptVersion(), Passes: oceanicAcceptanceRepeats,
		TurnObserved: "oceanic.pilot_turn_observed", Utterances: oceanicCorpus, Hear: oceanicHeard,
	}
	corpus.Run(t)
}
