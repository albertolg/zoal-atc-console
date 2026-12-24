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

// A transmission this controller heard and cannot place, which is D49.
//
// Three things used to share one answer and only one of them is this. A
// provider that failed and a reading the model was unsure of are still "say
// again", because nothing arrived or what arrived is in doubt. A transmission
// that is clear and has no procedural act is not: the pilot is stood by and
// then answered from what this position holds.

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

// The three doubts keep the answer they had.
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

// A pilot who has said something since is not answered at once: that newer
// transmission may be the thing to answer, and it may still be on its way
// here. So the answer waits, once.
func TestAnAnswerWaitsOnceForANewerTransmission(t *testing.T) {
	_, fired := spokenSince(t)
	assert.Nil(t, fired.Transmission, "not yet: the newer transmission may still arrive")
	assert.Equal(t, "oceanic_answer_deferred", fired.NoActionReason)
	require.Len(t, fired.Timers, 1, "and it will look again")
}

// If that newer transmission never reaches this position — it went to another
// controller, or nowhere — the pilot is still owed the answer they were stood
// by for. A replay of a real flight left a pilot stood by at FL330 with
// nothing, because this used to go silent on the assumption that the newer
// turn was "already on its way here". It was on a frequency nobody here staffed.
func TestAPilotStoodByIsAnsweredWhenTheirNewerTurnWentElsewhere(t *testing.T) {
	h, deferred := spokenSince(t)
	answered := scenario.AnswerNow(t, h, deferred)
	assert.NotContains(t, answered.Text, "say again")
}

// The timer is cleared only after its input is published, so a console that
// died between the two fires it again. Answering twice is worse than not
// answering at all.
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

// This position offers what it holds and nothing else. The enumeration rather
// than the whole prompt: the shared question's own examples name other
// positions' keys on purpose.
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
	// There is no radar here, so there is no observed position on the sheet
	// and no traffic. A sheet that does not carry something is this
	// position's answer to whether it can be said.
	assert.NotContains(t, sheet, "observed_altitude_ft")
	assert.NotContains(t, sheet, "radar_identified")
}

// standByOceanic is Gander with one position report already made.
//
// The report is what gives this seat anything to be asked about, and that is
// the point rather than a convenience: with no radar, every fact Oceanic holds
// is something the pilot told it. Before the first report its sheet is empty,
// which TestAPositionWithNothingToBeAskedAboutAnswersOnTheSpot covers.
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

// Before the first position report this seat holds nothing, so there is nothing
// to stand anybody by for.
//
// It is the clearest case of the rule and it belongs here rather than at a
// radar position: with no radar, every fact Oceanic has is something the pilot
// told it, so an aircraft that has said nothing yet is one this controller can
// report nothing about. Two transmissions to say what one says is worse than
// one, so it answers on the spot.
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

// "Unable" alone leaves a pilot where they were. Asked which next step fits,
// the model picks a key and this position says its own sentence for it.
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

// A key this position never offered is the sentence it always said.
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

// A transmission that repeats itself is the transcriber looping, not a pilot
// asking. Into Toronto on 27 October Ground heard "Arrivals, Arrivals,
// Arrivals, Arrivals", stood the pilot by and reasoned about it for five
// minutes. Nobody says a word three times running, so the words are in doubt
// and this is the answer it has always had.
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

// The answer is owed to a pilot on this frequency. One who has left has gone to
// whoever is next, and saying it here is talking into an empty channel.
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
