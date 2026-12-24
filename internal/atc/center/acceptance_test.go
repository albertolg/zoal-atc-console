//go:build model

package center_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Center's real-model suite is outside the hermetic gate, like the other roles'.
// Running it is an explicit request to test the configured model, so an
// unavailable provider is a failure rather than a skip.
const centerAcceptanceRepeats = 3

// centerCorpusVersion identifies the exact words below for a recorded run.
const centerCorpusVersion = "center-corpus-v1"

type centerUtterance struct {
	llmtest.Utterance
	// Identified puts the tested turn after the conversation it needs.
	Identified bool
}

var centerCorpus = []*centerUtterance{
	// One act each: what Center heard before "also" existed, kept so the longer
	// prompt is seen not to cost them.
	{Name: "check in", Says: "Montreal center, test one two three, flight level two three zero", Want: "check_in"},
	{Name: "radio check", Says: "Montreal center, test one two three, how do you read", Want: "radio_check"},
	{Name: "request higher", Identified: true, Says: "test one two three, request flight level three five zero", Want: "altitude_request"},
	{Name: "request direct", Identified: true, Says: "test one two three, request direct ANTEG", Want: "direct_request"},
	{Name: "weather deviation", Identified: true, Says: "test one two three, request deviation left of course for weather", Want: "weather_deviation"},
	{Name: "say again", Identified: true, Says: "test one two three, say again", Want: "say_again"},
	{Name: "mayday alone", Identified: true, Says: "mayday mayday mayday, test one two three, engine failure", Want: "distress"},

	{Name: "check in and higher", Says: "Montreal center, test one two three, flight level two three zero, request flight level three five zero",
		Want: "altitude_request", Also: []string{"check_in"}},
	{Name: "higher and direct", Identified: true, Says: "test one two three, request flight level three five zero, and direct ANTEG when able",
		Want: "altitude_request", Also: []string{"direct_request"}},
	{Name: "direct and pan pan", Identified: true, Says: "test one two three, request direct ANTEG, and pan pan, we have a sick passenger",
		Want: "urgency", Also: []string{"direct_request"}},
	{Name: "readback then smoke", Identified: true, Says: "descend flight level two four zero, test one two three, mayday, smoke in the cabin",
		Want: "distress", Also: []string{"readback"}},
}

func centerHeard(t *testing.T, judge *llmtest.Judge, said *centerUtterance) llmtest.Heard {
	t.Helper()
	ctx := context.Background()
	h := working(t, judge)
	if said.Identified {
		_, err := h.Pilot(ctx, "Montreal center, test one two three, flight level two three zero")
		require.NoError(t, err)
		require.True(t, centerState(t, h).Identified,
			"%q needs an identified aircraft before its tested turn; provider: %q", said.Name, judge.Judgement())
	}
	result, err := h.Pilot(ctx, said.Says)
	require.NoError(t, err)
	state := centerState(t, h)
	return llmtest.Heard{Intent: state.LastIntent, Also: state.AlsoHeard, Outcome: result.Outcome}
}

func TestConfiguredModelHearsCenterCorpus(t *testing.T) {
	corpus := llmtest.Corpus[*centerUtterance]{
		Version: centerCorpusVersion, Prompt: center.JudgePromptVersion(), Passes: centerAcceptanceRepeats,
		TurnObserved: "center.pilot_turn_observed", Utterances: centerCorpus, Hear: centerHeard,
	}
	corpus.Run(t)
}

// DAL1561's calls over Pueblo on 7 December, as the cockpit transcribed them,
// each alone after a mayday so that every one has to find the field (C101).
func TestConfiguredModelSendsAMaydayToTheFieldItNamed(t *testing.T) {
	judge, _ := llmtest.OpenJudge(t, 3*time.Minute)
	const bare = "Mayday, Mayday, Mayday, test one two three, engine fire both engines."
	for pass := 1; pass <= centerAcceptanceRepeats; pass++ {
		for _, calls := range [][]string{
			{"Mayday, Mayday, Mayday, Delta 1561 requesting direct KPUB, engine fire both engines."},
			{bare, "Landing K-U-P-U-B."},
			{bare, "Kilo, Papa, Uniform, Bravo."},
		} {
			t.Run(fmt.Sprintf("pass %d/%s", pass, calls[len(calls)-1]), func(t *testing.T) {
				h := overPuebloHeardBy(t, gliding, judge)
				spoken := ""
				for _, call := range calls {
					result, err := h.Pilot(context.Background(), call)
					require.NoError(t, err)
					require.NotNil(t, result.Transmission)
					spoken = result.Transmission.Text
				}
				assert.Contains(t, spoken, "cleared direct Pueblo airport", "provider: %q", judge.Judgement())
				t.Logf("answered: %q", spoken)
			})
		}
	}
}

// A pilot offered the nearest field takes it in whatever words they have
// (#1387).
func TestConfiguredModelHearsAnOfferedFieldTaken(t *testing.T) {
	judge, _ := llmtest.OpenJudge(t, 3*time.Minute)
	for pass := 1; pass <= centerAcceptanceRepeats; pass++ {
		for _, says := range []string{"affirm, we'll take that", "okay we'll go there, test one two three", "yes, vectors to that airport please"} {
			t.Run(fmt.Sprintf("pass %d/%s", pass, says), func(t *testing.T) {
				h := overPuebloWith(t, gliding, aroundPuebloHeardBy(judge))
				offered, err := h.Pilot(context.Background(), "Mayday, Mayday, Mayday, test one two three, engine failure.")
				require.NoError(t, err)
				require.NotNil(t, offered.Transmission)
				require.Contains(t, offered.Transmission.Text, "nearest suitable airport is Pueblo airport", "provider: %q", judge.Judgement())
				taken, err := h.Pilot(context.Background(), says)
				require.NoError(t, err)
				require.NotNil(t, taken.Transmission)
				assert.Contains(t, taken.Transmission.Text, "direct Pueblo airport", "provider: %q", judge.Judgement())
				t.Logf("answered: %q", taken.Transmission.Text)
			})
		}
	}
}
