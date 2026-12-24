package llmtest

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// corpusCall bounds one call while a corpus is being heard.
const corpusCall = 3 * time.Minute

// Utterance is one transmission and how it must be heard. A role's own
// utterance embeds it beside what the role needs to set the turn up.
type Utterance struct {
	Name string
	Says string
	// Want is the intent recorded in the role's private state.
	Want string
	// Also is what the transmission said besides, which must be recorded.
	Also []string
}

func (u *Utterance) utterance() *Utterance { return u }

// Spoken is a role's utterance: a type embedding Utterance, by its address.
type Spoken interface{ utterance() *Utterance }

// Heard is what a role made of one utterance: the intent and the other acts its
// state recorded, and the outcome of the turn.
type Heard struct {
	Intent  string
	Also    []string
	Outcome contract.Outcome
}

// Corpus is what pilots say to one role, and how the role hears it. The words,
// what they must be heard as and any further check are the role's.
type Corpus[U Spoken] struct {
	// Version identifies the exact words, and Prompt the prompt they are put to,
	// for a recorded run.
	Version, Prompt string
	// Passes is how many times the whole corpus is put to the model.
	Passes int
	// TurnObserved is the kind of event the role records a pilot's turn with.
	TurnObserved string
	Utterances   []U
	// Hear puts one utterance through the whole role.
	Hear func(t *testing.T, judge *Judge, said U) Heard
	// Check is what else must be true of an utterance heard as it should be.
	// Nil checks nothing more.
	Check func(t *testing.T, judge *Judge, said U)
}

// Run puts the corpus to the configured model, each utterance of each pass a
// subtest, and logs how many were heard.
func (c *Corpus[U]) Run(t *testing.T) {
	judge, name := OpenJudge(t, corpusCall)
	c.run(t, judge, name)
}

func (c *Corpus[U]) run(t *testing.T, judge *Judge, name string) {
	t.Logf("corpus %s, prompt %s, model %s, %d passes", c.Version, c.Prompt, name, c.Passes)
	heard, missed := 0, 0
	for pass := 1; pass <= c.Passes; pass++ {
		for _, said := range c.Utterances {
			t.Run(fmt.Sprintf("pass %d/%s", pass, said.utterance().Name), func(t *testing.T) {
				c.hear(t, judge, said)
				if t.Failed() {
					missed++
				} else {
					heard++
				}
			})
		}
	}
	t.Logf("heard %d of %d", heard, heard+missed)
}

// hear puts one utterance to the role and holds what it heard to what the
// utterance must be heard as, stopping at the first difference.
func (c *Corpus[U]) hear(t *testing.T, judge *Judge, spoken U) {
	said, got := spoken.utterance(), c.Hear(t, judge, spoken)
	if issue := JudgementIssue(got.Outcome.Events, c.TurnObserved); issue != "" {
		t.Logf("%q could not be read: %s\n  provider: %q", said.Name, issue, judge.Judgement())
	}
	answered := ""
	if got.Outcome.Transmission != nil {
		answered = got.Outcome.Transmission.Text
	}
	if got.Intent != said.Want {
		t.Errorf("heard %q as %s, wanted %s\n  words: %q\n  provider: %q\n  answered: %q",
			said.Name, got.Intent, said.Want, said.Says, judge.Judgement(), answered)
		return
	}
	for _, wanted := range said.Also {
		if !assert.Contains(t, got.Also, wanted,
			"%q also said %s; provider: %q", said.Name, wanted, judge.Judgement()) {
			return
		}
	}
	if c.Check != nil {
		c.Check(t, judge, spoken)
	}
	t.Logf("%q answered: %q", said.Name, answered)
}
