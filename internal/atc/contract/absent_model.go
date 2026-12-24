package contract

import (
	"context"
	"errors"
)

// ErrModelAbsent is the answer of a console that was started with no language
// model. It is a provider that is not there rather than one that failed, and
// every role already answers both the same way: a spoken or typed call it
// cannot understand is "say again", a readback it cannot check is unverified,
// a question it cannot place is the sentence the seat says when it does not
// know. A call made by button needs none of it (docs/architecture/pilot-menu.md).
var ErrModelAbsent = errors.New("atc contract: this console has no language model; calls are taken by button")

// AbsentModel is the language model of a console with none.
type AbsentModel struct{}

func (*AbsentModel) Invoke(context.Context, ModelRequest) (ModelResponse, error) {
	return ModelResponse{}, ErrModelAbsent
}
