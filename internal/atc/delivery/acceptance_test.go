//go:build model

// Delivery's language against the model that will actually hear it.
//
// Everything else in this package hands the controller a prewritten judgement.
// That proves the policy after an intent has been chosen and nothing about
// whether the production prompt can choose it, which is the one thing a pilot
// finds out first. This file runs the real prompt, the real schema, the real
// parser and the real confidence gate against the configured Ollama, over the
// corpus in corpus_test.go.
//
// It is behind a tag and out of `make gate` on purpose. The gate is hermetic
// and has to stay runnable on a machine with no model; this needs one, takes
// minutes, and its answer can change when nothing in this repository did — a
// different model, a different quantisation, a provider upgrade. That makes it
// a hardening command rather than a build check, and `make test-model` is how
// it is run.
//
// What is asserted is the intent the controller committed and what it then did
// about it. Never the confidence: a decimal that drifts by a hundredth is not a
// regression, and the words the provider chose to wrap its JSON in are not the
// golden result either.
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

// Repeats is how many times the corpus is put to the model.
//
// More than once because one lucky classification is not acceptance evidence.
// The provider is asked for temperature zero and a pinned seed, so a second
// answer that differs from the first is itself the finding: this console would
// be deciding a pilot's clearance on something that is not reproducible.
//
// Varying the seed would be the stronger test and needs a knob in
// internal/llm, which is outside this package. It is not done here, and
// docs/delivery.md says so rather than letting this look like more coverage
// than it is.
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
					// The acts behind the one that was answered. A transmission
					// that carried two things and was recorded as one is the
					// failure the ordered schema exists to prevent.
					assert.Contains(t, also, wanted,
						"%q also said %s, and the controller did not write it down",
						said.Name, wanted)
				}
				if said.Silent {
					// Deliberately nothing. A finished exchange is allowed to
					// finish, and this is the only kind that is.
					assert.Nil(t, transmission,
						"%q was answered %q", said.Name, spokenBy(transmission))
					return
				}
				// Everything else must have said something back. A turn a
				// controller answers with silence is one the pilot repeats.
				require.NotNil(t, transmission, "nothing was said back")
				require.NotEmpty(t, strings.TrimSpace(transmission.Text))
				if said.Answer != "" {
					// The cases where the intent proves nothing on its own: a
					// slot the model never extracted looks exactly like one it
					// extracted correctly, until the controller has to act.
					assert.Contains(t, transmission.Text, said.Answer,
						"%q was answered %q", said.Name, transmission.Text)
				}
			})
		}
	}

	t.Logf("%s, %s each on average, %d misheard", judge.Spent(), judge.Average(), misheard)
}

// The same words, twice, must reach the same controller decision. The provider
// is asked for temperature zero and a pinned seed; a console that decides a
// clearance on something it cannot reproduce has no defensible answer to "why
// was I cleared there".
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
