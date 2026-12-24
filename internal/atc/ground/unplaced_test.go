package ground_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A transmission Ground heard and cannot place, which is G36.
//
// The distinction every test here turns on is between three things that used
// to share one answer. A provider that failed and a reading the model was
// unsure of are still "say again", because nothing arrived or what arrived is
// in doubt. A transmission that is clear and has no procedural act is not: the
// pilot is stood by and then answered from what this position holds.

// A field whose configuration this console can read, so there is a runway in
// use to be asked about.
func answeringGround(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return complexGroundWorking(t, model, "25")
}

func TestGroundStandsAPilotByRatherThanTellingThemToSayAgain(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(),
		"ground, test one two three, we are showing a lot of activity on the east side")
	require.NoError(t, err)

	said := result.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategoryAdvisory, said.Category, "the words arrived")
	assert.NotContains(t, said.Text, "say again")
	assert.Contains(t, said.Text, "stand by")
	require.Len(t, result.Timers, 1)
	assert.Equal(t, "ground.answer_due", result.Timers[0].Kind)
}

func TestGroundReportsTheRunwayInUseWithoutClearingAnybodyOntoIt(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, which one are you using")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category)
	assert.False(t, answered.RequiresReadback, "reporting a runway is not clearing anybody onto it")
	assert.Contains(t, answered.Text, "runway in use")
	assert.NotContains(t, answered.Text, "cleared")
	assert.NotContains(t, answered.Text, "taxi to")
}

// The model picks the question and this controller decides the answer.
func TestGroundSpeaksItsOwnValueAndNotTheModels(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use: 33"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, which runway")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	assert.NotContains(t, answered.Text, "33", "no value the model wrote reaches the radio")
	assert.Contains(t, answered.Text, "runway in use")
}

func TestGroundStillSaysAgainToADoubtedReading(t *testing.T) {
	model := &scenario.Answering{Intent: "taxi_request", Confidence: 0.2}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground one two three mumble mumble")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Empty(t, result.Timers, "nobody is stood by for a transmission in doubt")
	assert.NotContains(t, model.Asked, contract.ModelTaskAnswer)
}

func TestGroundStillSaysAgainToAudioNobodyCouldRead(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure"}
	h := answeringGround(t, model)
	h.Heard(0.2)
	result, err := h.Pilot(context.Background(), "ground one two three [unintelligible]")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Empty(t, result.Timers)
	assert.NotContains(t, model.Asked, contract.ModelTaskAnswer)
}

func TestGroundSaysPlainlyWhenItHoldsNoFactForTheRequest(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Unable: "an expected delay, which this position has no fact for"}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, how long is the wait")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "say again")
	assert.NotContains(t, answered.Text, "delay", "the model's prose is recorded, never spoken")
}

func TestGroundAsksForTheRequestWheneverItDoesNotKnow(t *testing.T) {
	for _, one := range []struct {
		name  string
		model *scenario.Answering
	}{
		{"the provider failed", &scenario.Answering{Intent: "off_procedure", FailAnswer: true}},
		{"below the gate", &scenario.Answering{Intent: "off_procedure",
			Facts: []string{"runway_in_use"}, AnswerConfidence: 0.2}},
		{"no fact named", &scenario.Answering{Intent: "off_procedure"}},
		{"a fact nobody offered", &scenario.Answering{Intent: "off_procedure", Facts: []string{"cleared_altitude_ft"}}},
	} {
		t.Run(one.name, func(t *testing.T) {
			h := answeringGround(t, one.model)
			result, err := h.Pilot(context.Background(), "ground, test one two three, a question")
			require.NoError(t, err)
			answered := scenario.AnswerNow(t, h, result)
			assert.Contains(t, answered.Text, "say your request")
			assert.NotContains(t, answered.Text, "say again")
		})
	}
}

// spokenSince is a pilot stood by who has transmitted again since, and what
// this position does when the answer first falls due.
func spokenSince(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, a question")
	require.NoError(t, err)
	require.Len(t, result.Timers, 1)

	h.Captured(99)
	first, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	return h, first
}

// A pilot who has spoken since is not answered at once: the newer transmission
// may be the thing to answer and may still be on its way here.
func TestGroundWaitsOnceForANewerTransmission(t *testing.T) {
	_, fired := spokenSince(t)
	assert.Nil(t, fired.Transmission)
	assert.Equal(t, "ground_answer_deferred", fired.NoActionReason)
	require.Len(t, fired.Timers, 1)
}

// If that newer transmission never reaches Ground, the pilot is still owed the
// answer they were stood by for.
func TestGroundAnswersAPilotWhoseNewerTurnWentElsewhere(t *testing.T) {
	h, deferred := spokenSince(t)
	answered := scenario.AnswerNow(t, h, deferred)
	assert.NotContains(t, answered.Text, "say again")
}

func TestGroundAnswersOnlyOnce(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, a question")
	require.NoError(t, err)

	require.NotNil(t, scenario.AnswerNow(t, h, result))

	again, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "ground_no_question_outstanding", again.NoActionReason)
}

// Ground offers what it holds and nothing else. The runway is on the sheet
// because the field publishes a configuration; a clearance element never is,
// because that is another position's.
func TestGroundsSheetIsItsOwnFacts(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, a question")
	require.NoError(t, err)
	_ = scenario.AnswerNow(t, h, result)

	prompt := model.Asked[contract.ModelTaskAnswer]
	require.NotEmpty(t, prompt)
	// The enumeration rather than the whole prompt: the shared question's own
	// examples name other positions' keys on purpose, and what is under test
	// is what Ground offered.
	_, sheet, found := strings.Cut(prompt, "follow as JSON.")
	require.True(t, found, "the sheet is appended to the shared prompt")
	assert.Contains(t, sheet, "runway_in_use")
	assert.Contains(t, sheet, "tower_frequency")
	assert.NotContains(t, sheet, "cleared_altitude_ft", "a clearance is not Ground's to report")
	assert.NotContains(t, sheet, "assigned_squawk")
}

// Into Toronto the transcriber looped on "Arrivals", the model called it
// unknown, and Ground stood the pilot by and reasoned about it for five
// minutes while every other input it had waited. Nobody says a word three
// times running.
func TestGroundSaysAgainToATranscriberLooping(t *testing.T) {
	model := &scenario.Answering{Intent: "unknown", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(),
		"Clearance Delivery, Ground Center, Arrivals, Arrivals, Arrivals, Arrivals, Arrivals")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Empty(t, result.Timers, "nobody is stood by for the transcriber's loop")
	assert.NotContains(t, model.Asked, contract.ModelTaskAnswer)
}

// A number said three times is a number, and stands the pilot by as before.
func TestGroundStillStandsByForRepeatedDigits(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"runway_in_use"}}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(),
		"ground, test one two three, is gate one one one open")
	require.NoError(t, err)

	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "stand by")
}

// "Unable" alone leaves a pilot where they were. Asked which next step fits,
// the model picks a key and Ground says its own sentence, with the published
// frequency it looks up itself.
func TestGroundSaysWhoHasItWhenItIsUnable(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure",
		Unable: "a takeoff clearance, which is Tower's", Explain: "tower_handles_it"}
	h := answeringGround(t, model)
	result, err := h.Pilot(context.Background(), "ground, test one two three, can we go now")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	assert.Contains(t, answered.Text, "unable, that is Tower's, tower is on")
	assert.NotContains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "takeoff clearance", "the model's prose is never spoken")

	prompt := model.Asked[contract.ModelTaskExplain]
	assert.Contains(t, prompt, `"pilot_said":"ground, test one two three, can we go now"`)
	assert.Contains(t, prompt, `"what_they_wanted":"a takeoff clearance, which is Tower's"`)
	assert.Contains(t, prompt, `"key":"tower_handles_it"`)
}

// A key Ground never offered, or no explanation at all, is the sentence Ground
// always said.
func TestGroundFallsBackWhenTheExplanationNamesNothingItOffered(t *testing.T) {
	for _, explain := range []string{"", "cleared_for_takeoff"} {
		model := &scenario.Answering{Intent: "off_procedure",
			Unable: "an expected delay", Explain: explain}
		h := answeringGround(t, model)
		result, err := h.Pilot(context.Background(), "ground, test one two three, how long is the wait")
		require.NoError(t, err)

		answered := scenario.AnswerNow(t, h, result)
		assert.Contains(t, answered.Text, "unable, Ground has no information on that", explain)
		assert.NotContains(t, answered.Text, "takeoff", explain)
	}
}
