package center_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// These cover a transmission that is clear but has no procedural act. The pilot
// is stood by and then answered from what this position holds. A provider
// failure or a reading the model was unsure of is different, and gets "say
// again".

// unplacedModel gives one judgement and a separate answer to the follow-up,
// because such a turn costs two model calls with two different tasks.
type unplacedModel struct {
	// explain is the option the explanation after "unable" chooses.
	explain string
	// lookup is the open tier's conversation, one turn per round. An empty turn
	// is written by onLookup from what the conversation holds by then.
	lookup     []contract.ModelResponse
	onLookup   func(contract.ModelRequest) contract.ModelResponse
	intent     string
	confidence float64
	facts      []string
	unable     string
	answerConf float64
	failAnswer bool
	preface    []judgementStub
	prefaced   int
	asked      map[contract.ModelTask]string
}

func (u *unplacedModel) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if u.asked == nil {
		u.asked = map[contract.ModelTask]string{}
	}
	u.asked[request.Task] = request.Prompt
	reply := func(body any) (contract.ModelResponse, error) {
		return scenario.Reply(request, "answering", body)
	}
	switch request.Task {
	case contract.ModelTaskLookup:
		if len(u.lookup) == 0 {
			return contract.ModelResponse{}, errors.New("provider timed out")
		}
		turn := u.lookup[0]
		u.lookup = u.lookup[1:]
		if turn.Text == "" && len(turn.ToolCalls) == 0 && u.onLookup != nil {
			turn = u.onLookup(request)
		}
		turn.RequestID, turn.Task, turn.Provider, turn.Model = request.ID, request.Task, "test", "answering"
		return turn, nil
	case contract.ModelTaskExplain:
		if u.explain == "" {
			return contract.ModelResponse{}, errors.New("provider timed out")
		}
		return reply(map[string]any{"option": u.explain, "confidence": 0.9})
	case contract.ModelTaskAnswer:
		if u.failAnswer {
			return contract.ModelResponse{}, errors.New("provider timed out")
		}
		confidence := u.answerConf
		if confidence == 0 {
			confidence = 0.9
		}
		facts := u.facts
		if facts == nil {
			facts = []string{}
		}
		return reply(map[string]any{"facts": facts, "unable": u.unable, "confidence": confidence})
	case contract.ModelTaskReadback:
		return reply(map[string]any{"verdict": "correct", "confidence": 0.95})
	default:
		if u.prefaced < len(u.preface) {
			turn := u.preface[u.prefaced]
			u.prefaced++
			if turn.Slots == nil {
				turn.Slots = map[string]string{}
			}
			return reply(turn)
		}
		confidence := u.confidence
		if confidence == 0 {
			confidence = 0.95
		}
		return reply(judgementStub{
			Intent: u.intent, Confidence: confidence, Slots: map[string]string{},
		})
	}
}

func TestAConfidentlyUnplaceableTurnIsStoodBy(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"observed_altitude_ft"}}
	_, result := smoothRide(t, model)

	said := result.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategoryAdvisory, said.Category, "the words arrived")
	assert.NotContains(t, said.Text, "say again")
	assert.Contains(t, said.Text, "stand by")
	assert.False(t, said.RequiresReadback)
	require.Len(t, result.Timers, 1, "the controller owes an answer and notes it")
	assert.Equal(t, "center.answer_due", result.Timers[0].Kind)
	assert.False(t, result.Timers[0].Cancel)
}

func TestTheAnswerIsAnAdvisoryInThisControllersWords(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"observed_altitude_ft"}}
	h, result := smoothRide(t, model)

	answered := scenario.AnswerNow(t, h, result)
	scenario.AssertFactReported(t, answered)
}

// A doubted or unreadable turn is answered with "say again".
func TestADoubtedOrUnreadableTurnStillSaysAgain(t *testing.T) {
	t.Run("the model was unsure of what it read", func(t *testing.T) {
		model := &unplacedModel{intent: "altitude_request", confidence: 0.2}
		scenario.AssertSaysAgain(t, standByCenter(t, model), "mumble mumble")
		assert.NotContains(t, model.asked, contract.ModelTaskAnswer,
			"a doubted reading is never put to the answering question")
	})
	t.Run("the provider did not answer at all", func(t *testing.T) {
		scenario.AssertSaysAgain(t, standByCenter(t, scenario.Unanswering()), "anything at all")
	})
}

func TestARequestThisPositionHoldsNoFactForIsSaidPlainly(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure",
		unable: "an expected delay, which this position has no fact for"}
	h, result := smoothRide(t, model)

	answered := scenario.AnswerNow(t, h, result)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "say again")
	assert.NotContains(t, answered.Text, "delay",
		"the model's prose about what they wanted is recorded, never spoken")
}

func TestEveryWayOfNotKnowingAsksForTheRequest(t *testing.T) {
	for _, one := range []struct {
		name  string
		model *unplacedModel
	}{
		{"the provider failed", &unplacedModel{intent: "off_procedure", failAnswer: true}},
		{"below the gate", &unplacedModel{intent: "off_procedure",
			facts: []string{"observed_altitude_ft"}, answerConf: 0.2}},
		{"no fact named", &unplacedModel{intent: "off_procedure"}},
		{"a key nobody offered", &unplacedModel{intent: "off_procedure",
			facts: []string{"a_fact_this_seat_never_had"}}},
	} {
		t.Run(one.name, func(t *testing.T) {
			model := one.model
			h, result := smoothRide(t, model)
			answered := scenario.AnswerNow(t, h, result)
			assert.Contains(t, answered.Text, "say your request")
			assert.NotContains(t, answered.Text, "say again")
		})
	}
}

// spokenSince is a pilot who was stood by and has transmitted again since, with
// what this position does when the answer first falls due.
func spokenSince(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	model := &unplacedModel{intent: "off_procedure", facts: []string{"observed_altitude_ft"}}
	h, result := smoothRide(t, model)
	require.Len(t, result.Timers, 1)

	h.Captured(99)
	first, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	return h, first
}

// A newer transmission may be the thing to answer and may still be on its way
// here, so the answer waits for it, once.
func TestAnAnswerWaitsOnceForANewerTransmission(t *testing.T) {
	_, fired := spokenSince(t)
	assert.Nil(t, fired.Transmission, "not yet: the newer transmission may still arrive")
	assert.Equal(t, "center_answer_deferred", fired.NoActionReason)
	require.Len(t, fired.Timers, 1, "and it will look again")
}

// If the newer transmission never reaches this position, because it went to
// another controller or to nobody, the pilot is still owed the answer they were
// stood by for.
func TestAPilotStoodByIsAnsweredWhenTheirNewerTurnWentElsewhere(t *testing.T) {
	h, deferred := spokenSince(t)
	answered := scenario.AnswerNow(t, h, deferred)
	assert.NotContains(t, answered.Text, "say again")
}

// The timer is cleared only after its input is published, so a console that
// dies in between fires it again. The repeat must not answer twice.
func TestTheAnswerIsNotGivenTwice(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"observed_altitude_ft"}}
	h, result := smoothRide(t, model)

	require.NotNil(t, scenario.AnswerNow(t, h, result))

	again, err := h.Fire(context.Background(), result.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
	assert.Equal(t, "center_no_question_outstanding", again.NoActionReason)
}

// This position offers only the facts it holds. The check is on the list of
// facts and not the whole prompt, because the shared question's examples
// deliberately name other positions' keys.
func TestTheSheetIsThisPositionsOwnFacts(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"observed_altitude_ft"}}
	h, result := smoothRide(t, model)
	_ = scenario.AnswerNow(t, h, result)

	prompt := model.asked[contract.ModelTaskAnswer]
	require.NotEmpty(t, prompt, "the answering question was asked")
	_, sheet, found := strings.Cut(prompt, "follow as JSON.")
	require.True(t, found)
	assert.Contains(t, sheet, "observed_altitude_ft")
	assert.NotContains(t, sheet, "runway_in_use", "a runway is not Center's to report")
}

// smoothRide is a centre judging with model, and a pilot's remark it cannot
// place.
func smoothRide(t *testing.T, model contract.LanguageModel) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	h := standByCenter(t, model)
	result, err := h.Pilot(context.Background(), "center, test one two three, smooth ride up here today")
	require.NoError(t, err)
	return h, result
}

// standByCenter is an aircraft in Montreal's airspace, so the altitude the
// console observes is a fact it can report.
func standByCenter(t *testing.T, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, model)
}

// "Unable" is followed by a next step: the model picks a key, and this position
// says its own sentence for it.
func TestUnableSaysWhatThePilotCanDoInstead(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "something this position has no fact for",
		explain: "request_direct"}
	h := standByCenter(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, can we cut the corner")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category)
	assert.Contains(t, answered.Text, "unable, say the fix you are requesting direct.")
	assert.NotContains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "no fact for", "the model's prose is never spoken")
	assert.Contains(t, model.asked[contract.ModelTaskExplain], `"key":"nobody_has_it"`)
}

// A key this position never offered is ignored, and the plain "unable" is said.
func TestUnableWithAnInventedNextStepIsSaidPlainly(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", unable: "something this position has no fact for",
		explain: "cleared_for_takeoff"}
	h := standByCenter(t, model)
	heard, err := h.Pilot(context.Background(), "center, test one two three, can we cut the corner")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "takeoff")
}
