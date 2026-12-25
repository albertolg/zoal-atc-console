//go:build model

// Delivery's language against the configured model.
//
// The rest of this package hands the controller a prewritten judgement, which
// proves the policy after an intent has been chosen but not that the production
// prompt can choose it. This file runs the real prompt, schema, parser and
// confidence gate against Ollama, over the corpus in corpus_test.go.
//
// It is behind a build tag and out of `make gate` because it needs a model,
// takes minutes, and can change its answer when nothing in this repository did.
// Run it with `make test-model`.
//
// It asserts the intent the controller committed and what it then did, never
// the confidence or the exact JSON the provider returned.
package delivery_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// Repeats is how many times the corpus is put to the model. The provider is
// asked for temperature zero and a pinned seed, so a second answer that differs
// from the first is a failure in itself.
//
// Varying the seed would be a stronger test, but internal/llm has no setting
// for it; docs/delivery.md records the gap.
const Repeats = 2

// heard runs one utterance through a whole Delivery and reports the intent it
// committed, everything else it heard in the same breath, and what it said.
func heard(t *testing.T, judge *llmtest.Judge, said utterance) (string, []string, *contract.Transmission) {
	t.Helper()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judge, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})
	if said.Opening != "" {
		_, err := h.Pilot(context.Background(), said.Opening)
		require.NoError(t, err)
	}
	result, err := h.Pilot(context.Background(), said.Says)
	require.NoError(t, err)
	state := deliveryState(t, h)
	if issue := llmtest.JudgementIssue(result.Events, "delivery.pilot_turn_observed"); issue != "" {
		t.Logf("%q: the judgement could not be read: %s\n  the provider said: %q",
			said.Name, issue, judge.Last())
	}
	return state.LastIntent, state.AlsoHeard, result.Transmission
}

func TestTheConfiguredModelHearsWhatPilotsSay(t *testing.T) {
	judge, name := llmtest.OpenJudge(t, 3*time.Minute)

	t.Logf("corpus %s, prompt %s, model %s, temperature 0 seed 1234, %d passes",
		CorpusVersion, delivery.JudgePromptVersion(), name, Repeats)

	misheard := 0
	for pass := 1; pass <= Repeats; pass++ {
		for _, said := range corpus {
			said := said
			t.Run(fmt.Sprintf("pass %d/%s", pass, said.Name), func(t *testing.T) {
				intent, also, transmission := heard(t, judge, said)
				if intent != said.Want {
					misheard++
					t.Errorf("heard %q as %s, wanted %s\n  words: %q\n  answered: %s",
						said.Name, intent, said.Want, said.Says, spokenBy(transmission))
					return
				}
				for _, wanted := range said.Also {
					// The acts behind the one that was answered must be
					// recorded too.
					assert.Contains(t, also, wanted,
						"%q also said %s, and the controller did not write it down",
						said.Name, wanted)
				}
				if said.Silent {
					// An acknowledgement ends the exchange and gets no reply.
					assert.Nil(t, transmission,
						"%q was answered %q", said.Name, spokenBy(transmission))
					return
				}
				// Any other turn needs a reply, or the pilot repeats it.
				require.NotNil(t, transmission, "nothing was said back")
				require.NotEmpty(t, strings.TrimSpace(transmission.Text))
				if said.Answer != "" {
					// A slot the model failed to extract does not change the
					// intent, only what the controller says.
					assert.Contains(t, transmission.Text, said.Answer,
						"%q was answered %q", said.Name, transmission.Text)
				}
			})
		}
	}

	t.Logf("%s, %s each on average, %d misheard", judge.Spent(), judge.Average(), misheard)
}

// The same words must reach the same controller decision every time, since the
// provider is asked for temperature zero and a pinned seed.
func TestTheModelAnswersTheSameWordsTheSameWay(t *testing.T) {
	judge, _ := llmtest.OpenJudge(t, 3*time.Minute)

	for _, said := range corpus {
		said := said
		t.Run(said.Name, func(t *testing.T) {
			first, _, firstSaid := heard(t, judge, said)
			second, _, secondSaid := heard(t, judge, said)
			require.Equal(t, first, second, "the same words were heard two ways")
			require.Equal(t, spokenBy(firstSaid), spokenBy(secondSaid),
				"the same words produced two different transmissions")
		})
	}
}

func spokenBy(transmission *contract.Transmission) string {
	if transmission == nil {
		return "(nothing)"
	}
	return transmission.Text
}
