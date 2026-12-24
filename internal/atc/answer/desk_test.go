package answer_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var towerQuestions = answer.Desk{
	Role:     contract.RoleTower,
	Unplaced: "tower.turn_unplaced", Prepared: "tower.question_prepared",
	Deferred: "tower.question_deferred", Retired: "tower.question_retired",
	Answered: "tower.question_answered", Elsewhere: "tower.question_elsewhere",
	Unanswered: "tower.question_unanswered",
	AnswerDue:  "tower.answer_due", TimerID: "tower:answer",
}

var asked = time.Date(2026, 11, 13, 17, 0, 0, 0, time.UTC)

func said(text string, ordinal uint64) contract.Input {
	return contract.Input{
		EventID: "evt-1", ReceivedAt: asked,
		Flight:     contract.FlightView{ActiveFrequencyHz: 119_900_000, TurnsCaptured: ordinal},
		Station:    contract.StationView{FrequencyHz: 119_900_000},
		Transcript: &contract.Transcript{Text: text, Ordinal: ordinal},
	}
}

// reduce puts everything a recorder holds onto the question, as a role's
// reducer does.
func reduce(t *testing.T, question **answer.Question, rec contract.Recorder) {
	t.Helper()
	for _, event := range rec.Events {
		handled, err := towerQuestions.Apply(question, event)
		require.NoError(t, err)
		require.True(t, handled, event.Kind)
	}
}

func TestAnUnderstoodTurnIsStoodByAndRemembered(t *testing.T) {
	var rec contract.Recorder
	standing, due := towerQuestions.Unplaceable(&rec, said("  is the ILS in use today  ", 4), func() int { return 2 })

	assert.Equal(t, answer.StandBy, standing)
	assert.Equal(t, contract.TimerChange{ID: "tower:answer", Kind: "tower.answer_due", Deadline: asked}, due,
		"already due: the wait is the model's")

	var question *answer.Question
	reduce(t, &question, rec)
	require.NotNil(t, question)
	assert.Equal(t, "is the ILS in use today", question.Said)
	assert.Equal(t, uint64(4), question.Ordinal)
}

func TestALoopingTranscriptIsInDoubtAndNothingOnTheSheetIsSaidAtOnce(t *testing.T) {
	question := &answer.Question{Said: "an older question"}

	var looping contract.Recorder
	standing, _ := towerQuestions.Unplaceable(&looping, said("arrivals, arrivals, arrivals", 2), func() int {
		t.Fatal("the sheet is not looked at for words in doubt")
		return 0
	})
	assert.Equal(t, answer.InDoubt, standing)
	reduce(t, &question, looping)
	assert.Nil(t, question, "nothing is left outstanding")

	var empty contract.Recorder
	standing, _ = towerQuestions.Unplaceable(&empty, said("what is the ceiling", 3), func() int { return 0 })
	assert.Equal(t, answer.NothingToOffer, standing)
}

func TestANewerTransmissionRetiresTheQuestion(t *testing.T) {
	question := &answer.Question{Said: "what is the ceiling", Ordinal: 3}

	var same contract.Recorder
	towerQuestions.Overtaken(&same, question, said("what is the ceiling", 3))
	assert.Empty(t, same.Events)

	var newer contract.Recorder
	towerQuestions.Overtaken(&newer, question, said("request taxi", 4))
	reduce(t, &question, newer)
	assert.Nil(t, question)
}

func TestTheAnswerWaitsOnceIsPreparedAndIsSaidOnTheNextActivation(t *testing.T) {
	question := &answer.Question{Said: "what is the ceiling", Ordinal: 3}
	timer := func(turns uint64) contract.Input {
		input := said("", turns)
		input.Transcript = nil
		return input
	}

	// The pilot has spoken since, and that turn has not reached this position.
	var first contract.Recorder
	turn := towerQuestions.Due(&first, question, timer(4))
	assert.Equal(t, answer.WaitOnce, turn.Step)
	assert.Equal(t, asked.Add(8*time.Second), turn.Timer.Deadline)
	reduce(t, &question, first)
	require.True(t, question.Deferred)

	// It never came: the answer is worked out, and held one activation.
	var second contract.Recorder
	turn = towerQuestions.Due(&second, question, timer(4))
	require.Equal(t, answer.Prepare, turn.Step)
	second.Add(towerQuestions.Prepared, towerQuestions.Reporting([]string{"ceiling"}, "ceiling two thousand."))
	reduce(t, &question, second)
	require.NotNil(t, question.Prepared)

	var third contract.Recorder
	turn = towerQuestions.Due(&third, question, timer(4))
	assert.Equal(t, answer.Say, turn.Step)
	assert.Equal(t, "ceiling two thousand.", turn.Text)
	require.Len(t, third.Events, 2)
	assert.Equal(t, "tower.question_answered", third.Events[1].Kind)
	reduce(t, &question, third)
	assert.Nil(t, question, "no path answers a pilot and leaves the question standing")

	var fourth contract.Recorder
	assert.Equal(t, answer.NothingOwed, towerQuestions.Due(&fourth, question, timer(4)).Step)
}

func TestAnAircraftThatHasLeftTheFrequencyIsNotAnswered(t *testing.T) {
	question := &answer.Question{Said: "what is the ceiling", Ordinal: 3}
	gone := said("", 3)
	gone.Transcript = nil
	gone.Flight.ActiveFrequencyHz = 121_900_000

	var rec contract.Recorder
	assert.Equal(t, answer.Unreachable, towerQuestions.Due(&rec, question, gone).Step)
	reduce(t, &question, rec)
	assert.Nil(t, question)
}

func TestEveryWayOfNotKnowingIsOneFindingWithAReason(t *testing.T) {
	nothing := towerQuestions.Find(context.Background(), nil, nil, nil, answer.Situation{}, said("", 3), answer.Question{Said: "x"}, 1)
	assert.False(t, nothing.Answered())
	assert.Equal(t, "no_facts_to_answer_from", nothing.Reason)

	unasked := towerQuestions.Find(context.Background(), nil, []answer.Fact{{Key: "ceiling", Detail: "2000"}}, nil,
		answer.Situation{}, said("", 3), answer.Question{Said: "what is the ceiling"}, 1)
	assert.False(t, unasked.Answered())
	assert.NotEmpty(t, unasked.Reason, "a question that cannot be asked is still not an answer")
}

// The answer reads the exchanges and never the aircraft or its plan: the
// measurement that chose this is on Desk.Find.
func TestTheAnswerIsAskedWithTheExchangesAlone(t *testing.T) {
	var seen contract.ModelRequest
	towerQuestions.Find(context.Background(),
		replies(`{"facts":["ceiling"],"unable":"","confidence":0.9}`, &seen),
		[]answer.Fact{{Key: "ceiling", Detail: "2000"}}, nil,
		answer.Situation{Ownship: atTheHoldLine, Plan: filedToLAX, Recent: []contract.Exchange{
			{Pilot: "tower, AC21 holding short", Controller: "AC21, hold short, landing traffic", By: contract.RoleTower},
		}},
		said("", 3), answer.Question{Said: "what's that cloud base"}, 1)
	assert.Equal(t, answer.ContextPromptVersion, seen.PromptVersion)
	assert.Contains(t, seen.Prompt, "AC21, hold short, landing traffic")
	assert.NotContains(t, seen.Prompt, `"aircraft"`)
	assert.NotContains(t, seen.Prompt, `"flight_plan"`)
}

func TestAnEventThatIsNotTheDesksIsLeftToTheRole(t *testing.T) {
	var question *answer.Question
	event, err := contract.Event("tower.landing_cleared", struct{}{})
	require.NoError(t, err)
	handled, err := towerQuestions.Apply(&question, event)
	require.NoError(t, err)
	assert.False(t, handled)
}

// A reply is recorded in English and kept in the words the pilot will hear.
func TestAReplyIsKeptInEnglishAndInThePilotsLanguage(t *testing.T) {
	messages, err := contract.NewMessages(map[contract.Language]map[string]string{
		contract.LanguageEnglish: {"roger": "roger"},
		contract.LanguageFrench:  {"roger": "reçu"},
	})
	require.NoError(t, err)
	replied := answer.RepliedIn(messages)
	record := func(text string) answer.Reply { return answer.Reply{Text: text} }

	french := contract.Input{Flight: contract.FlightView{Language: contract.LanguageFrench}}
	assert.Equal(t, answer.Reply{Text: "roger", Spoken: "reçu", Language: contract.LanguageFrench},
		replied(french, messages.Line("roger"), record))
	assert.Equal(t, answer.Reply{Text: "roger"}, replied(contract.Input{}, messages.Line("roger"), record))

	turn := answer.Turn{Text: "roger", Spoken: "reçu", Language: contract.LanguageFrench}
	assert.Equal(t, "reçu", turn.Words().In(contract.LanguageFrench))
	assert.Equal(t, "roger", turn.Words().In(contract.LanguageEnglish))
}
