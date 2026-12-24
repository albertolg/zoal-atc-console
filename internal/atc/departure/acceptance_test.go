//go:build model

package departure_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Departure's real-model suite is outside the hermetic gate, like the other roles'.
// Running it is an explicit request to test the configured model, so an
// unavailable provider is a failure rather than a skip.
const departureAcceptanceRepeats = 3

// departureCorpusVersion identifies the exact words below for a recorded run.
const departureCorpusVersion = "departure-corpus-v1"

type departureUtterance struct {
	llmtest.Utterance
	// Identified puts the tested turn after the conversation it needs.
	Identified bool
}

var departureCorpus = []*departureUtterance{
	// One act each: what Departure heard before "also" existed, kept so the longer
	// prompt is seen not to cost them.
	{Name: "check in", Says: "Ottawa departure, test one two three, passing two thousand for five thousand", Want: "check_in"},
	{Name: "radio check", Says: "Ottawa departure, test one two three, how do you read", Want: "radio_check"},
	{Name: "whisper-damaged check in", Says: "ottawa the parture test 1 2 3 passing 2000 for 5000", Want: "check_in"},
	{Name: "request higher", Identified: true, Says: "test one two three, request higher, flight level two three zero", Want: "altitude_request"},
	{Name: "vectors on course", Identified: true, Says: "test one two three, request vectors on course", Want: "vector_request"},
	{Name: "climb readback", Identified: true, Says: "climb and maintain eight thousand, test one two three", Want: "readback"},
	{Name: "mayday alone", Identified: true, Says: "mayday mayday mayday, test one two three, engine failure", Want: "distress"},

	{Name: "check in and vectors", Says: "Ottawa departure, test one two three, passing two thousand for five thousand, request vectors on course",
		Want: "check_in", Also: []string{"vector_request"}},
	{Name: "check in and pan pan", Says: "Ottawa departure, test one two three, passing three thousand, pan pan, sick passenger on board",
		Want: "urgency", Also: []string{"check_in"}},
	{Name: "higher and smoke", Identified: true, Says: "test one two three, request higher, and we have smoke in the cockpit",
		Want: "distress", Also: []string{"altitude_request"}},
	{Name: "readback then fire", Identified: true, Says: "climb and maintain eight thousand, test one two three, and we have an engine fire",
		Want: "distress", Also: []string{"readback"}},
}

func departureHeard(t *testing.T, judge *llmtest.Judge, said *departureUtterance) llmtest.Heard {
	t.Helper()
	ctx := context.Background()
	h := ottawa(t, judge)
	h.World(out(4, 45, 2500))
	if said.Identified {
		_, err := h.Pilot(ctx, "Ottawa departure, test one two three, passing two thousand for five thousand")
		require.NoError(t, err)
		require.True(t, departureState(t, h).Identified,
			"%q needs an identified aircraft before its tested turn; provider: %q", said.Name, judge.Judgement())
	}
	result, err := h.Pilot(ctx, said.Says)
	require.NoError(t, err)
	state := departureState(t, h)
	return llmtest.Heard{Intent: state.LastIntent, Also: state.AlsoHeard, Outcome: result.Outcome}
}

func TestConfiguredModelHearsDepartureCorpus(t *testing.T) {
	corpus := llmtest.Corpus[*departureUtterance]{
		Version: departureCorpusVersion, Prompt: departure.JudgePromptVersion(), Passes: departureAcceptanceRepeats,
		TurnObserved: "departure.pilot_turn_observed", Utterances: departureCorpus, Hear: departureHeard,
	}
	corpus.Run(t)
}

// A pilot offered the nearest field takes it in whatever words they have
// (#1387).
func TestConfiguredModelHearsAnOfferedFieldTaken(t *testing.T) {
	judge, _ := llmtest.OpenJudge(t, 3*time.Minute)
	for pass := 1; pass <= departureAcceptanceRepeats; pass++ {
		for _, says := range []string{"affirm, we'll take that", "okay we'll go there, test one two three", "yes, vectors to that airport please"} {
			t.Run(fmt.Sprintf("pass %d/%s", pass, says), func(t *testing.T) {
				h := inDistressHeardBy(t, judge)
				offered, err := h.Pilot(context.Background(), "Mayday, Mayday, Mayday, test one two three, engine failure.")
				require.NoError(t, err)
				require.NotNil(t, offered.Transmission)
				require.Contains(t, offered.Transmission.Text, "nearest suitable airport is Gatineau airport", "provider: %q", judge.Judgement())
				taken, err := h.Pilot(context.Background(), says)
				require.NoError(t, err)
				require.NotNil(t, taken.Transmission)
				assert.Contains(t, taken.Transmission.Text, "direct Gatineau airport", "provider: %q", judge.Judgement())
				t.Logf("answered: %q", taken.Transmission.Text)
			})
		}
	}
}
