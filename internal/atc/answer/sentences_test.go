package answer_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func saying(words string) func(string) contract.Words {
	return func(callsign string) contract.Words { return contract.Addressed(callsign, contract.Literal(words)) }
}

func towerSentences(t *testing.T) answer.Sentences {
	t.Helper()
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{contract.LanguageEnglish: {"roger": "roger"}})
	require.NoError(t, err)
	return answer.Sentences{
		SayAgain: saying("say again"), StandBy: saying("stand by"), SayRequest: saying("say your request"),
		Replied: answer.RepliedIn(messages),
	}
}

func fromAC21(text string) contract.Input {
	input := said(text, 4)
	input.Flight.Callsign = "AC21"
	return input
}

func TestAnUnplacedCallIsToldWhatItsStandingIs(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		offered    int
		category   contract.TransmissionCategory
		words      string
		timers     int
	}{
		{"understood", "is the ILS in use today", 2, contract.CategoryAdvisory, "AC21, stand by", 1},
		{"looping", "arrivals, arrivals, arrivals", 2, contract.CategorySayAgain, "AC21, say again", 0},
		{"nothing to look through", "what is the ceiling", 0, contract.CategoryAdvisory, "AC21, say your request", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var rec contract.Recorder
			category, words, timers := towerQuestions.Place(&rec, fromAC21(tt.text), towerSentences(t), func() int { return tt.offered })
			assert.Equal(t, tt.category, category)
			assert.Equal(t, tt.words, words.In(contract.LanguageEnglish))
			assert.Len(t, timers, tt.timers, "only a pilot stood by is owed an answer")
			assert.Len(t, rec.Events, 1)
		})
	}
}

func TestWhatWasFoundIsReportedAndEveryOtherWayAsksForTheRequest(t *testing.T) {
	sentences, input := towerSentences(t), fromAC21("")
	facts := answer.Finding{Keys: []string{"ceiling", "wind"}}

	reported := towerQuestions.Report(sentences, input, facts, contract.Literal("ceiling two thousand."))
	assert.Equal(t, towerQuestions.Reporting(facts.Keys, "AC21, ceiling two thousand."), reported)

	unsaid := towerQuestions.Report(sentences, input, facts, nil)
	assert.Equal(t, towerQuestions.NotKnown("no_phrasing_for_ceiling+wind", "AC21, say your request"), unsaid)

	unknown := towerQuestions.Report(sentences, input, answer.Finding{Reason: "timed out"}, nil)
	assert.Equal(t, towerQuestions.NotKnown("timed out", "AC21, say your request"), unknown)
}

func TestAPressedQuestionIsAnsweredOnlyFromAFactStillHeld(t *testing.T) {
	press := func(key string) (string, bool) {
		input := fromAC21("")
		input.Transcript.Selection = &contract.Selection{Key: key}
		words, answered := towerQuestions.Pressed(context.Background(), nil, input,
			func() []answer.Fact {
				return []answer.Fact{{Key: "ceiling", Detail: "2000"}, {Key: "wind", Detail: "calm"}}
			},
			func(keys []string) contract.Words {
				if keys[0] == "wind" {
					return nil
				}
				return contract.Literal("ceiling two thousand.")
			})
		if !answered {
			return "", false
		}
		return words.In(contract.LanguageEnglish), true
	}

	said, answered := press(contract.AskKey("ceiling"))
	assert.True(t, answered)
	assert.Equal(t, "AC21, ceiling two thousand.", said)
	for _, key := range []string{contract.AskKey("visibility"), contract.AskKey("wind"), "ready", contract.SayAgainKey} {
		_, answered := press(key)
		assert.False(t, answered, key)
	}
}

func TestNothingIsLookedUpForACallThatPressedNoQuestion(t *testing.T) {
	_, answered := towerQuestions.Pressed(context.Background(), nil, fromAC21("request taxi"),
		func() []answer.Fact { t.Fatal("the sheet is not looked at"); return nil }, nil)
	assert.False(t, answered)
}
