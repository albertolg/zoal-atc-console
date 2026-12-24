package scenario

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Scripted models. A scenario proves a role's policy, not a language model's
// reading of English, so it says what the model concluded and is about what the
// controller did next.

// Judgement is one transmission as a role's judging question reads it.
type Judgement struct {
	Intent     string            `json:"intent"`
	Confidence float64           `json:"confidence"`
	Slots      map[string]string `json:"slots"`
	// Also is the acts behind the first, for a transmission that did more
	// than one thing.
	Also []Judgement `json:"also,omitempty"`
}

// ReadbackVerdict is the shared readback check's answer, as a scenario states
// it.
type ReadbackVerdict struct {
	Verdict    string  `json:"verdict"`
	Confidence float64 `json:"confidence"`
	Element    string  `json:"element,omitempty"`
	Expected   string  `json:"expected,omitempty"`
	Heard      string  `json:"heard,omitempty"`
	Missing    bool    `json:"missing,omitempty"`
}

// ReadBackCorrectly is a good readback, which is what most scenarios are about
// the far side of.
func ReadBackCorrectly() ReadbackVerdict {
	return ReadbackVerdict{Verdict: "correct", Confidence: 0.96}
}

// ReadBackWrongly is a pilot who said an element as something it is not.
func ReadBackWrongly(element, expected, heard string) ReadbackVerdict {
	return ReadbackVerdict{
		Verdict: "incorrect", Confidence: 0.94,
		Element: element, Expected: expected, Heard: heard,
	}
}

// ReadBackWithout is a pilot who did not say a required element at all. It is a
// different answer from ReadBackWrongly and controllers treat it differently.
func ReadBackWithout(element, expected string) ReadbackVerdict {
	return ReadbackVerdict{
		Verdict: "incorrect", Confidence: 0.92,
		Element: element, Expected: expected, Missing: true,
	}
}

// AnswerReadback replies to the shared readback check and leaves every other
// model call alone. It reports whether it answered, so a stub can hand the rest
// to whatever it was already doing, and so a readback never consumes a turn
// from a scenario's sequence of judgements. A verdict that says nothing is a
// good readback.
func AnswerReadback(request contract.ModelRequest, verdict ReadbackVerdict) (contract.ModelResponse, bool) {
	if request.Task != contract.ModelTaskReadback {
		return contract.ModelResponse{}, false
	}
	if verdict.Verdict == "" {
		verdict = ReadBackCorrectly()
	}
	reply, err := Reply(request, "readback", verdict)
	return reply, err == nil
}

// Reply is a test model's reply to request: body, as JSON.
func Reply(request contract.ModelRequest, model string, body any) (contract.ModelResponse, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: string(encoded),
		Provider: "test", Model: model, CompletedAt: time.Now(),
	}, nil
}

// Judging is a model that reads every transmission the same way, and every
// readback as a good one.
func Judging(intent string, confidence float64, slots map[string]string) contract.LanguageModel {
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		if reply, answered := AnswerReadback(request, ReadBackCorrectly()); answered {
			return reply, nil
		}
		return replyJudging(request, "fixed", Judgement{Intent: intent, Confidence: confidence, Slots: slots})
	})
}

// ReplyInTurn judges the next of a scenario's planned turns and moves spoke past
// it, so one scenario can feed several transmissions in sequence: a request,
// then a readback. The readback check is answered with verdict and consumes no
// turn. More transmissions than were planned is an error.
func ReplyInTurn(request contract.ModelRequest, turns []Judgement, spoke *int, verdict ReadbackVerdict) (contract.ModelResponse, error) {
	if reply, answered := AnswerReadback(request, verdict); answered {
		return reply, nil
	}
	if *spoke >= len(turns) {
		return contract.ModelResponse{}, fmt.Errorf("scenario spoke more times than it planned for")
	}
	turn := turns[*spoke]
	*spoke++
	return replyJudging(request, "sequence", turn)
}

// replyJudging is a judging model's reply, with the empty slots a real one
// writes where a scenario named none.
func replyJudging(request contract.ModelRequest, model string, judged Judgement) (contract.ModelResponse, error) {
	if judged.Slots == nil {
		judged.Slots = map[string]string{}
	}
	return Reply(request, model, judged)
}

// errTimedOut is a provider that did not answer.
var errTimedOut = errors.New("provider timed out")

// Unanswering is a model whose provider never answers.
func Unanswering() contract.LanguageModel {
	return contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{}, errTimedOut
	})
}
