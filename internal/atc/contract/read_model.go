package contract

import (
	"context"
	"fmt"
)

// InvokeReadable asks the model until what it wrote can be read, at most a
// number of times, and returns the last failure to read it otherwise.
//
// Each asking after the first is under an ID of its own, so the shared
// completion cache does not hand back the same unreadable text. A provider
// error is not retried: that is a timeout or an outage, and internal/llm
// already bounds those. How an answer is read, and what an unreadable one
// means, are the caller's.
func InvokeReadable[T any](ctx context.Context, model LanguageModel, request ModelRequest, attempts int, read func(text string) (T, error)) (T, error) {
	var none T
	var unread error
	id := request.ID
	for attempt := range attempts {
		if attempt > 0 {
			request.ID = id + ":again:" + fmt.Sprint(attempt)
		}
		response, err := model.Invoke(ctx, request)
		if err != nil {
			return none, err
		}
		answer, err := read(response.Text)
		if err == nil {
			return answer, nil
		}
		unread = err
		if ctx.Err() != nil {
			break
		}
	}
	return none, unread
}
