package oceanic_test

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

// A transmission this controller heard and cannot place.
//
// A provider failure or a reading the model was unsure of is answered "say
// again". A clear transmission with no procedural act is not: the pilot is
// stood by and then answered from what this position holds.

func TestAConfidentlyUnplaceableTurnIsStoodBy(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)

	said := result.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategoryAdvisory, said.Category, "the words arrived")
	assert.NotContains(t, said.Text, "say again")
	assert.Contains(t, said.Text, "stand by")
	assert.False(t, said.RequiresReadback)
	require.Len(t, result.Timers, 1, "the controller owes an answer and notes it")
	assert.Equal(t, "oceanic.answer_due", result.Timers[0].Kind)
	assert.False(t, result.Timers[0].Cancel)
}

func TestTheAnswerIsAnAdvisoryInThisControllersWords(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	scenario.AssertFactReported(t, answered)
}

// A transmission in doubt is answered "say again".
func TestADoubtedOrUnreadableTurnStillSaysAgain(t *testing.T) {
	t.Run("the model was unsure of what it read", func(t *testing.T) {
		model := &scenario.Answering{Intent: "level_request", Confidence: 0.2}
		scenario.AssertSaysAgain(t, standByOceanic(t, model), "mumble mumble")
		assert.NotContains(t, model.Asked, contract.ModelTaskAnswer,
			"a doubted reading is never put to the answering question")
	})
	t.Run("the provider did not answer at all", func(t *testing.T) {
		scenario.AssertSaysAgain(t, working(t, scenario.Unanswering()), "anything at all")
	})
}

func TestARequestThisPositionHoldsNoFactForIsSaidPlainly(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure",
		Unable: "an expected delay, which this position has no fact for"}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, result)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "say again")
	assert.NotContains(t, answered.Text, "delay",
		"the model's prose about what they wanted is recorded, never spoken")
}

func TestEveryWayOfNotKnowingAsksForTheRequest(t *testing.T) {
	for _, one := range []struct {
		name  string
		model *scenario.Answering
	}{
		{"the provider failed", &scenario.Answering{Intent: "off_procedure", FailAnswer: true}},
		{"below the gate", &scenario.Answering{Intent: "off_procedure",
			Facts: []string{"reported_level_ft"}, AnswerConfidence: 0.2}},
		{"no fact named", &scenario.Answering{Intent: "off_procedure"}},
		{"a key nobody offered", &scenario.Answering{Intent: "off_procedure",
			Facts: []string{"a_fact_this_seat_never_had"}}},
	} {
		t.Run(one.name, func(t *testing.T) {
			model := one.model
			h := standByOceanic(t, model)
			result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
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
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)
	require.Len(t, result.Timers, 1)

	h.Captured(99)
	first, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	return h, first
}

// An answer waits once when the pilot has transmitted again, because that newer
// transmission may be the one to answer.
func TestAnAnswerWaitsOnceForANewerTransmission(t *testing.T) {
	_, fired := spokenSince(t)
	assert.Nil(t, fired.Transmission, "not yet: the newer transmission may still arrive")
	assert.Equal(t, "oceanic_answer_deferred", fired.NoActionReason)
	require.Len(t, fired.Timers, 1, "and it will look again")
}

// If the newer transmission never reaches this position, because it went to
// another controller or to an unstaffed frequency, the pilot is still owed the
// answer.
func TestAPilotStoodByIsAnsweredWhenTheirNewerTurnWentElsewhere(t *testing.T) {
	h, deferred := spokenSince(t)
	answered := scenario.AnswerNow(t, h, deferred)
	assert.NotContains(t, answered.Text, "say again")
}

// The timer is cleared only after its input is published, so a console that
// dies between the two fires it again. The second firing says nothing.
func TestTheAnswerIsNotGivenTwice(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)

	require.NotNil(t, scenario.AnswerNow(t, h, result))

	again, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "oceanic_no_question_outstanding", again.NoActionReason)
}

// This position offers only the facts it holds. The test reads the list of
// facts rather than the whole prompt, because the shared question's own
// examples name other positions' keys.
func TestTheSheetIsThisPositionsOwnFacts(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)
	_ = scenario.AnswerNow(t, h, result)

	prompt := model.Asked[contract.ModelTaskAnswer]
	require.NotEmpty(t, prompt, "the answering question was asked")
	_, sheet, found := strings.Cut(prompt, "follow as JSON.")
	require.True(t, found)
	assert.Contains(t, sheet, "reported_level_ft")
	// With no radar, there is no observed position and no traffic on the sheet.
	assert.NotContains(t, sheet, "observed_altitude_ft")
	assert.NotContains(t, sheet, "radar_identified")
}

// standByOceanic is Gander with one position report already made. Every fact
// Oceanic holds comes from the pilot, so before the first report its sheet is
// empty (TestAPositionWithNothingToBeAskedAboutAnswersOnTheSpot).
func standByOceanic(t *testing.T, model *scenario.Answering) *scenario.Harness {
	t.Helper()
	model.Preface = append([]judgementStub{{
		Intent: "position_report", Confidence: 0.95,
		Slots: map[string]string{"altitude_ft": "35000", "next_fix": "five two north four zero west"},
	}}, model.Preface...)
	h := working(t, model)
	_, err := h.Pilot(context.Background(),
		"gander, test one two three, position five one north five zero west, flight level three five zero")
	require.NoError(t, err)
	return h
}

// Before the first position report this position holds no facts, so it answers
// at once rather than standing the pilot by.
func TestAPositionWithNothingToBeAskedAboutAnswersOnTheSpot(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := working(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)

	said := result.Transmission
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "say your request")
	assert.NotContains(t, said.Text, "say again", "the words arrived perfectly well")
	assert.Empty(t, result.Timers, "nothing to look through is nothing to wait for")
	assert.NotContains(t, model.Asked, contract.ModelTaskAnswer,
		"the answering question is not asked over an empty sheet")
}

// "Unable" comes with a next step. The model picks a key for the step that
// fits, and this position says its own sentence for it.
func TestUnableSaysWhatThePilotCanDoInstead(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Unable: "something this position has no fact for",
		Explain: "send_position_report"}
	h := standByOceanic(t, model)
	heard, err := h.Pilot(context.Background(), "test one two three, do you need anything from us")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category)
	assert.Contains(t, answered.Text, "unable, send your position report")
	assert.NotContains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "no fact for", "the model's prose is never spoken")
	assert.Contains(t, model.Asked[contract.ModelTaskExplain], `"key":"nobody_has_it"`)
}

// A key this position never offered gets the plain "unable" sentence.
func TestUnableWithAnInventedNextStepIsSaidPlainly(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Unable: "something this position has no fact for",
		Explain: "cleared_for_takeoff"}
	h := standByOceanic(t, model)
	heard, err := h.Pilot(context.Background(), "test one two three, do you need anything from us")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "takeoff")
}

// A word repeated three times running is the transcriber looping, so the
// transmission is in doubt and is not put to the answering question.
func TestATransmissionThatRepeatsItselfIsNotStoodByFor(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	result, err := h.Pilot(context.Background(), "test one two three, quiet quiet quiet out here")
	require.NoError(t, err)

	said := result.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategorySayAgain, said.Category)
	assert.Empty(t, result.Timers, "nobody is stood by for a looping transcript")
	assert.NotContains(t, model.Asked, contract.ModelTaskAnswer,
		"and the sheet is not put to the answering question over it")
}

// An answer owed to a pilot who has left the frequency is not transmitted.
func TestAnAnswerToAnAircraftThatHasLeftTheFrequencyIsSilence(t *testing.T) {
	model := &scenario.Answering{Intent: "off_procedure", Facts: []string{"reported_level_ft"}}
	h := standByOceanic(t, model)
	heard, err := h.Pilot(context.Background(), "test one two three, quiet out here tonight")
	require.NoError(t, err)
	require.Len(t, heard.Timers, 1)

	h.Tune(shanwick)
	gone, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, gone.Transmission)
	assert.Equal(t, "aircraft_not_addressable_on_oceanic_frequency", gone.NoActionReason)
	assert.Empty(t, gone.Timers, "the question is retired rather than left running")
}
