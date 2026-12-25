package delivery_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A transmission this controller heard and cannot place.
//
// A provider failure or a reading the model was unsure of is answered "say
// again". A confident unknown is not: the words were clear and only the request
// is not on this position's list, so the pilot is told to stand by and then
// answered.

// answers is a model that judges one way and answers the follow-up another. One
// of these turns takes two calls: the judge says "unknown", and the answering
// question says which facts were wanted. With facts empty the model names
// nothing.
type answers struct {
	// explain is the option the explanation after "unable" chooses.
	explain string
	// intent and confidence are what the judge returns. preface is what it
	// returns before that, for a scenario that needs a clearance issued first.
	intent     string
	confidence float64
	preface    []judgementStub
	prefaced   int
	// facts are the keys the answering question names, and unable is its
	// reason for naming none.
	facts  []string
	unable string
	// answerConfidence defaults to a value above the gate.
	answerConfidence float64
	// failAnswer makes the provider fail the answering call only.
	failAnswer bool
	// asked records the prompts by task, so a test can prove what reached the
	// model.
	asked map[contract.ModelTask]string
}

func (a *answers) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if a.asked == nil {
		a.asked = map[contract.ModelTask]string{}
	}
	a.asked[request.Task] = request.Prompt

	reply := func(body any) (contract.ModelResponse, error) {
		encoded, err := json.Marshal(body)
		if err != nil {
			return contract.ModelResponse{}, err
		}
		return contract.ModelResponse{
			RequestID: request.ID, Task: request.Task, Text: string(encoded),
			Provider: "test", Model: "answering", CompletedAt: time.Now(),
		}, nil
	}

	switch request.Task {
	case contract.ModelTaskExplain:
		if a.explain == "" {
			return contract.ModelResponse{}, errors.New("provider timed out")
		}
		return reply(map[string]any{"option": a.explain, "confidence": 0.9})
	case contract.ModelTaskAnswer:
		if a.failAnswer {
			return contract.ModelResponse{}, errors.New("provider timed out")
		}
		confidence := a.answerConfidence
		if confidence == 0 {
			confidence = 0.9
		}
		facts := a.facts
		if facts == nil {
			facts = []string{}
		}
		return reply(map[string]any{
			"facts": facts, "unable": a.unable, "confidence": confidence,
		})
	case contract.ModelTaskReadback:
		response, _ := answerReadback(request, readBackCorrectly())
		return response, nil
	default:
		if a.prefaced < len(a.preface) {
			turn := a.preface[a.prefaced]
			a.prefaced++
			turn.Slots = orEmpty(turn.Slots)
			return reply(actsOf(turn))
		}
		confidence := a.confidence
		if confidence == 0 {
			confidence = 0.95
		}
		return reply(actsOf(judgementStub{a.intent, confidence, map[string]string{}}))
	}
}

// clearedOttawa is a CYOW Delivery holding one issued clearance, which is what
// most of these questions are about. The stub judges the request first and then
// answers "unknown" to everything after it.
func clearedOttawa(t *testing.T, model *answers) *scenario.Harness {
	t.Helper()
	model.preface = append([]judgementStub{requestingCYYZ()}, model.preface...)
	h := ottawa(t, model)
	issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")
	return h
}

func TestAConfidentUnknownIsStoodByRatherThanToldToSayAgain(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := ottawa(t, model)
	heard, err := h.Pilot(context.Background(), "delivery, one two three, what is the deal with the wind out there")
	require.NoError(t, err)

	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategoryAdvisory, said.Category,
		"the words arrived, so this is not a say again")
	assert.NotContains(t, said.Text, "say again")
	assert.Contains(t, said.Text, "stand by")
	assert.False(t, said.RequiresReadback)

	require.Len(t, heard.Outcome.Timers, 1, "the controller owes an answer and notes it")
	timer := heard.Outcome.Timers[0]
	assert.Equal(t, "delivery.answer_due", timer.Kind)
	assert.False(t, timer.Cancel)
	assert.False(t, timer.Deadline.After(harnessClock),
		"the deadline is already past: the wait that matters is the model's, on the next activation")
}

// The answer is this controller's own words for a fact it already held.
func TestTheAnswerIsSpokenInThisControllersOwnWords(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk", "altimeter"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, remind us of the code and the pressure")
	require.NoError(t, err)
	require.Contains(t, heard.Outcome.Transmission.Text, "stand by")

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category,
		"reporting a fact decides nothing, so it is an advisory")
	assert.False(t, answered.RequiresReadback, "nothing here is a clearance to repeat")
	assert.Contains(t, answered.Text, "squawk")
	assert.Contains(t, answered.Text, "altimeter")
	assert.NotContains(t, answered.Text, "say again")
}

// The model only chooses which fact is wanted. A value it attaches to the key
// is ignored in favour of the one this controller holds.
func TestTheValueSpokenIsThisControllersAndNotTheModels(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk: 7777"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, confirm the code")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.NotContains(t, answered.Text, "7777", "no value the model wrote reaches the radio")
	assert.Contains(t, answered.Text, "squawk")
}

// A reading the model was not sure of is a transmission in doubt, so it is not
// reasoned over.
func TestADoubtedReadingIsStillToldToSayAgain(t *testing.T) {
	model := &answers{intent: "clearance_request", confidence: 0.2}
	h := ottawa(t, model)
	heard, err := h.Pilot(context.Background(), "delivery one two three mumble mumble")
	require.NoError(t, err)

	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategorySayAgain, said.Category)
	assert.Contains(t, said.Text, "say again")
	assert.Empty(t, heard.Outcome.Timers, "nobody is stood by for a transmission in doubt")
	assert.NotContains(t, model.asked, contract.ModelTaskAnswer,
		"a doubted reading is not put to the answering question")
}

// Audio the transcriber could barely read did not arrive, whatever the judge
// made of it.
func TestAnUnknownNobodyCouldHearIsStillToldToSayAgain(t *testing.T) {
	model := &answers{intent: "unknown"}
	h := ottawa(t, model)
	h.Heard(0.2)
	heard, err := h.Pilot(context.Background(), "delivery one two three [unintelligible]")
	require.NoError(t, err)

	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategorySayAgain, said.Category)
	assert.Empty(t, heard.Outcome.Timers)
	assert.NotContains(t, model.asked, contract.ModelTaskAnswer)
}

// A doubted act with a confident mayday behind it is a mayday. The doubt
// belongs only to the act the model put first.
func TestAConfidentEmergencyBehindADoubtedActIsStillAnEmergency(t *testing.T) {
	speaker := &speaking{}
	model := contract.LanguageModelFunc(
		func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
			if request.Task != contract.ModelTaskJudge {
				return speaker.Invoke(context.Background(), request)
			}
			body, err := json.Marshal(actsOf(
				judgementStub{"clearance_request", 0.2, map[string]string{}},
				judgementStub{"distress", 0.95, map[string]string{"problem": "smoke in the cockpit"}},
			))
			if err != nil {
				return contract.ModelResponse{}, err
			}
			return contract.ModelResponse{
				RequestID: request.ID, Task: request.Task, Text: string(body),
				Provider: "test", Model: "compound", CompletedAt: time.Now(),
			}, nil
		})

	h := ottawa(t, model)
	heard, err := h.Pilot(context.Background(), "delivery one two three mumble, we have smoke in the cockpit")
	require.NoError(t, err)
	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategoryEmergencyAssistance, said.Category,
		"a mumbled request does not make the mayday behind it doubtful")
	assert.NotContains(t, said.Text, "say again")
}

// A request that is understood but needs a fact this position does not hold is
// answered plainly. The model's reason is recorded, not spoken.
func TestARequestThisPositionHoldsNoFactForIsSaidPlainly(t *testing.T) {
	model := &answers{
		intent: "unknown",
		unable: "expected departure delay, which this position has no fact for",
	}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, how long is the wait looking")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "say again")
	assert.NotContains(t, answered.Text, "delay",
		"the model's prose about what they wanted is recorded, never spoken")
}

// Every way of failing to name a fact asks for the request again, not for the
// words to be repeated.
func TestNotKnowingAsksForTheRequestRatherThanTheWords(t *testing.T) {
	for _, one := range []struct {
		name  string
		model *answers
	}{
		{"the provider failed", &answers{intent: "unknown", failAnswer: true}},
		{"below the gate", &answers{intent: "unknown",
			facts: []string{"assigned_squawk"}, answerConfidence: 0.2}},
		{"no fact named", &answers{intent: "unknown"}},
		{"a fact nobody offered", &answers{intent: "unknown", facts: []string{"runway_in_use"}}},
	} {
		t.Run(one.name, func(t *testing.T) {
			h := clearedOttawa(t, one.model)
			heard, err := h.Pilot(context.Background(), "one two three, a question")
			require.NoError(t, err)
			answered := scenario.AnswerNow(t, h, heard)
			assert.Contains(t, answered.Text, "say your request")
			assert.NotContains(t, answered.Text, "say again")
			assert.Equal(t, contract.CategoryAdvisory, answered.Category)
		})
	}
}

// spokenSince is a pilot stood by who has transmitted again since, and what
// this position does when the answer first falls due.
func spokenSince(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, confirm the code")
	require.NoError(t, err)
	require.Len(t, heard.Outcome.Timers, 1)

	// One more transmission captured than when the question was asked, as when
	// the pilot is still talking.
	h.Captured(99)
	first, err := h.Fire(context.Background(), heard.Outcome.Timers[0])
	require.NoError(t, err)
	return h, first
}

// An answer waits once when the pilot has transmitted again, because that newer
// transmission may be the one to answer.
func TestAnAnswerWaitsOnceForANewerTransmission(t *testing.T) {
	_, fired := spokenSince(t)
	assert.Nil(t, fired.Transmission, "not yet: the newer transmission may still arrive")
	assert.Equal(t, "delivery_answer_deferred", fired.NoActionReason)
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

// A pilot who has retuned cannot hear the answer, so it is not transmitted.
func TestAnAnswerIsNotTransmittedToAnAircraftThatHasRetuned(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, confirm the code")
	require.NoError(t, err)

	h.Tune(groundChannel)
	fired, err := h.Fire(context.Background(), heard.Outcome.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, fired.Outcome.Transmission)
	assert.Contains(t, fired.Outcome.NoActionReason, "not_addressable")
}

// A position with no facts to report answers at once instead of standing the
// pilot by.
func TestAPositionWithNoFactsAnswersOnTheSpot(t *testing.T) {
	model := &answers{intent: "unknown"}
	h := working(t, "CYND", "CYND_DEL", delivery.Dependencies{Model: model})
	heard, err := h.Pilot(context.Background(), "delivery, one two three, a question")
	require.NoError(t, err)

	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "say your request")
	assert.Empty(t, heard.Outcome.Timers, "nothing to look through is nothing to wait for")
	assert.NotContains(t, model.asked, contract.ModelTaskAnswer)
}

// The timer is cleared only after its input is published, so a console that
// dies between the two fires it again. The second firing says nothing.
func TestAnAnswerIsNotGivenTwice(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, confirm the code")
	require.NoError(t, err)

	first := scenario.AnswerNow(t, h, heard)
	require.NotNil(t, first)

	again, err := h.Fire(context.Background(), heard.Outcome.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, again.Outcome.Transmission)
	assert.Equal(t, "delivery_no_question_outstanding", again.Outcome.NoActionReason)
}

// One question at a time: a second unplaceable transmission replaces the first
// rather than queueing behind it, so the pilot is answered about what they
// asked last.
func TestASecondQuestionReplacesTheFirst(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := clearedOttawa(t, model)
	first, err := h.Pilot(context.Background(), "one two three, first question")
	require.NoError(t, err)
	second, err := h.Pilot(context.Background(), "one two three, second question")
	require.NoError(t, err)

	require.Len(t, second.Outcome.Timers, 1)
	assert.Equal(t, first.Outcome.Timers[0].ID, second.Outcome.Timers[0].ID,
		"the same timer, so scheduling it replaces rather than adds")
}

// The answering question is offered only the facts this position actually
// holds, not everything it could hold.
func TestTheSheetOffersOnlyFactsThisPositionHas(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"altimeter"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, a question")
	require.NoError(t, err)
	_ = scenario.AnswerNow(t, h, heard)

	sheet := model.asked[contract.ModelTaskAnswer]
	require.NotEmpty(t, sheet, "the answering question was asked")
	assert.Contains(t, sheet, "assigned_squawk", "a clearance was issued, so there is a code")
	assert.Contains(t, sheet, "altimeter", "the field reported, so there is a setting")
	assert.Contains(t, sheet, "ground_frequency", "Ottawa publishes one Ground position")
	assert.Contains(t, sheet, "transition_altitude_ft")
	assert.NotContains(t, sheet, "runway_in_use", "the runway is not this position's to say")
}

// The answering call can take a long time. Its answer is held back one
// activation, so a transmission that arrived meanwhile is heard first and
// retires the question, and the held answer is never said.
func TestANewerTransmissionQueuedDuringTheAnswerRetiresIt(t *testing.T) {
	model := &answers{intent: "unknown", facts: []string{"assigned_squawk"}}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, confirm the code")
	require.NoError(t, err)

	prepared, err := h.Fire(context.Background(), heard.Outcome.Timers[0])
	require.NoError(t, err)
	require.Nil(t, prepared.Outcome.Transmission)
	require.Len(t, prepared.Outcome.Timers, 1)

	// The pilot's next call was queued while the model worked, so it reaches
	// this position before the held answer does.
	model.preface = append(model.preface, judgementStub{Intent: "radio_check", Confidence: 0.95})
	_, err = h.Pilot(context.Background(), "one two three, radio check")
	require.NoError(t, err)

	late, err := h.Fire(context.Background(), prepared.Outcome.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, late.Outcome.Transmission, "the stale question is not answered")
	assert.Equal(t, "delivery_no_question_outstanding", late.Outcome.NoActionReason)
}

// A fragment such as "Transitions." names nobody and asks nothing. It is a
// transmission in doubt, so it is not put to the answering question.
func TestAFragmentIsSaidAgainRatherThanStoodBy(t *testing.T) {
	model := &answers{intent: "off_procedure", facts: []string{"assigned_squawk"}}
	h := ottawa(t, model)
	heard, err := h.Pilot(context.Background(), "Transitions.")
	require.NoError(t, err)

	said := heard.Outcome.Transmission
	require.NotNil(t, said)
	assert.Equal(t, contract.CategorySayAgain, said.Category)
	assert.Contains(t, said.Text, "say again")
	assert.Empty(t, heard.Outcome.Timers, "nothing to work out, so nobody is stood by")
	assert.NotContains(t, model.asked, contract.ModelTaskAnswer)
}

// "Unable" comes with a next step. The model picks a key for the step that
// fits, and this position says its own sentence for it.
func TestUnableSaysWhatThePilotCanDoInstead(t *testing.T) {
	model := &answers{intent: "off_procedure", unable: "something this position has no fact for",
		explain: "ground_handles_it"}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, can we push now")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, contract.CategoryAdvisory, answered.Category)
	assert.Contains(t, answered.Text, "unable, that is Ground's")
	assert.NotContains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "no fact for", "the model's prose is never spoken")
	assert.Contains(t, model.asked[contract.ModelTaskExplain], `"key":"nobody_has_it"`)
	assert.NotContains(t, model.asked[contract.ModelTaskExplain], "request_ifr_clearance",
		"a pilot already cleared is not told to ask for a clearance")
}

// A key this position never offered gets the plain "unable" sentence.
func TestUnableWithAnInventedNextStepIsSaidPlainly(t *testing.T) {
	model := &answers{intent: "off_procedure", unable: "something this position has no fact for",
		explain: "cleared_for_takeoff"}
	h := clearedOttawa(t, model)
	heard, err := h.Pilot(context.Background(), "one two three, can we push now")
	require.NoError(t, err)

	answered := scenario.AnswerNow(t, h, heard)
	assert.Contains(t, answered.Text, "no information on that")
	assert.NotContains(t, answered.Text, "takeoff")
}
