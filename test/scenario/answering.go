package scenario

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// Answering judges a transmission one way and answers the follow-up another,
// because a turn a controller cannot place costs two model calls with two
// different tasks: what was said, and which of the position's facts it wanted.
type Answering struct {
	// Intent and Confidence are what the judge returns. A confidence left
	// out is a sure one.
	Intent     string
	Confidence float64
	// Preface is what the judge returns before that, one a transmission.
	Preface []Judgement
	// Facts are the keys the answering question names, and Unable is its
	// reason for naming none.
	Facts  []string
	Unable string
	// AnswerConfidence is how sure it is of them. Left out, it is sure.
	AnswerConfidence float64
	// FailAnswer makes the provider fail the answering call only.
	FailAnswer bool
	// Explain is the option the explanation after "unable" chooses. Left out,
	// the provider fails that call.
	Explain string
	// Asked is the last prompt of each task, so a test can prove what reached
	// the model.
	Asked map[contract.ModelTask]string

	prefaced int
}

// Invoke answers a request by its task.
func (a *Answering) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	if a.Asked == nil {
		a.Asked = map[contract.ModelTask]string{}
	}
	a.Asked[request.Task] = request.Prompt
	if reply, answered := AnswerReadback(request, ReadBackCorrectly()); answered {
		return reply, nil
	}
	switch request.Task {
	case contract.ModelTaskExplain:
		if a.Explain == "" {
			return contract.ModelResponse{}, errTimedOut
		}
		return Reply(request, "answering", map[string]any{"option": a.Explain, "confidence": 0.9})
	case contract.ModelTaskAnswer:
		if a.FailAnswer {
			return contract.ModelResponse{}, errTimedOut
		}
		return Reply(request, "answering", map[string]any{
			"facts": append([]string{}, a.Facts...), "unable": a.Unable,
			"confidence": sureUnless(a.AnswerConfidence, 0.9),
		})
	}
	if a.prefaced < len(a.Preface) {
		turn := a.Preface[a.prefaced]
		a.prefaced++
		return replyJudging(request, "answering", turn)
	}
	return replyJudging(request, "answering",
		Judgement{Intent: a.Intent, Confidence: sureUnless(a.Confidence, 0.95)})
}

// sureUnless is the confidence a scenario stated, and sure where it stated none.
func sureUnless(stated, sure float64) float64 {
	if stated == 0 {
		return sure
	}
	return stated
}

// AnswerNow fires the answer a stand-by owes, as activation would, and returns
// what was transmitted. The answer is worked out on one activation and said on
// the next.
func AnswerNow(t testing.TB, h *Harness, heard atcruntime.Result) *contract.Transmission {
	t.Helper()
	require.Len(t, heard.Timers, 1, "the stand-by owes an answer")
	prepared, err := h.Fire(context.Background(), heard.Timers[0])
	require.NoError(t, err)
	require.Nil(t, prepared.Transmission, "worked out, and held back one activation")
	require.Len(t, prepared.Timers, 1)
	fired, err := h.Fire(context.Background(), prepared.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, fired.Transmission, "a pilot stood by is answered")
	return fired.Transmission
}

// AssertFactReported is an answer that names a fact the position holds, and is
// neither a clearance nor any of the sentences for not having one.
func AssertFactReported(t testing.TB, answered *contract.Transmission) {
	t.Helper()
	assert.Equal(t, contract.CategoryAdvisory, answered.Category, "reporting a fact decides nothing")
	assert.False(t, answered.RequiresReadback, "nothing here is a clearance to repeat")
	assert.NotContains(t, answered.Text, "say again")
	assert.NotContains(t, answered.Text, "say your request",
		"a fact was chosen, so this is the answer and not the floor")
	assert.NotContains(t, answered.Text, "no information on that")
	assert.NotEmpty(t, answered.Text)
}

// AssertSaysAgain has the pilot say words the position is in doubt of, and
// requires it to ask for them again and stand nobody by.
func AssertSaysAgain(t testing.TB, h *Harness, words string) {
	t.Helper()
	result, err := h.Pilot(context.Background(), words)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategorySayAgain, result.Transmission.Category)
	assert.Empty(t, result.Timers, "nobody is stood by for a transmission in doubt")
}
