package contract_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A request that reaches the model is a request somebody can go and read in the
// rotating debug log and answer for. Every field the log needs is one the
// request has to carry, so a request that cannot be answered after the fact is
// refused before it is sent rather than after.
func TestARequestIsRefusedUnlessItCouldBeAnsweredAfterwards(t *testing.T) {
	whole := func() *contract.ModelRequest {
		request := &contract.ModelRequest{
			ID:            "req-1",
			Role:          contract.RoleCenter,
			Task:          contract.ModelTaskGenerate,
			PromptVersion: "center.generate.v3",
			Prompt:        "You are Toronto Centre.",
		}
		return request
	}

	assert.NoError(t, whole().Validate())

	for _, test := range []struct {
		name   string
		break_ func(request *contract.ModelRequest)
		want   string
	}{
		{
			name:   "no id to go and read",
			break_: func(request *contract.ModelRequest) { request.ID = "  " },
			want:   "atc contract: model request id is required",
		}, {
			// A request no position owns cannot be given to a model service,
			// and a position that is not one is a typo in the role.
			name:   "a position that is not one",
			break_: func(request *contract.ModelRequest) { request.Role = "area 51" },
			want:   `atc contract: unknown controller role "area 51"`,
		}, {
			// The task names what the model is for, so the log can be read by
			// task. A typo here sends the request to a prompt nobody wrote.
			name:   "a task nobody wrote a prompt for",
			break_: func(request *contract.ModelRequest) { request.Task = "generate " },
			want:   `atc contract: unknown model task "generate "`,
		}, {
			// Without the prompt version there is no way to tell which words
			// produced a bad answer.
			name:   "no prompt version",
			break_: func(request *contract.ModelRequest) { request.PromptVersion = "" },
			want:   "atc contract: model prompt version is required",
		}, {
			name:   "no prompt",
			break_: func(request *contract.ModelRequest) { request.Prompt = "   " },
			want:   "atc contract: model prompt is required",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := whole()
			test.break_(request)
			assert.EqualError(t, request.Validate(), test.want)
		})
	}
}

// A response is kept for the same reason a request is. The one field the log
// cannot reconstruct is the hash of the prompt, because the prompt is gone by
// the time the answer is bad.
func TestAResponseIsRefusedUnlessItCouldBeTracedBackToItsPrompt(t *testing.T) {
	hash := strings.Repeat("a", 64)
	completed := time.Date(2026, 12, 21, 18, 40, 12, 0, time.UTC)

	whole := func() *contract.ModelResponse {
		response := &contract.ModelResponse{
			RequestID:     "req-1",
			Task:          contract.ModelTaskGenerate,
			Text:          "Divert to CYUL.",
			Provider:      "ollama",
			Model:         "gpt-oss:20b",
			PromptSHA256:  hash,
			CompletedAt:   completed,
			LatencyMillis: 812,
		}
		return response
	}

	assert.NoError(t, whole().Validate())

	for _, test := range []struct {
		name   string
		break_ func(response *contract.ModelResponse)
		want   string
	}{
		{
			name:   "no request it answers",
			break_: func(response *contract.ModelResponse) { response.RequestID = "" },
			want:   "atc contract: model response request id is required",
		}, {
			name:   "a task nobody asked for",
			break_: func(response *contract.ModelResponse) { response.Task = "" },
			want:   `atc contract: unknown model task ""`,
		}, {
			name:   "no words and nothing to say next",
			break_: func(response *contract.ModelResponse) { response.Text = "   " },
			want:   "atc contract: model response text is required",
		}, {
			name:   "no provider to blame",
			break_: func(response *contract.ModelResponse) { response.Provider = "" },
			want:   "atc contract: model response provider and model are required",
		}, {
			name:   "no model to blame",
			break_: func(response *contract.ModelResponse) { response.Model = " " },
			want:   "atc contract: model response provider and model are required",
		}, {
			// Anything but sixty-four hex characters is not a hash of
			// anything, and half a hash is not more useful than none.
			name:   "a hash that is not a hash",
			break_: func(response *contract.ModelResponse) { response.PromptSHA256 = "a3f1" },
			want:   "atc contract: model response prompt hash is invalid",
		}, {
			// Without a time there is no latency to compare a retry against.
			name:   "no time it came back",
			break_: func(response *contract.ModelResponse) { response.CompletedAt = time.Time{} },
			want:   "atc contract: model response completion time is required",
		}, {
			name:   "a negative latency",
			break_: func(response *contract.ModelResponse) { response.LatencyMillis = -1 },
			want:   "atc contract: model response latency cannot be negative",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := whole()
			test.break_(response)
			assert.EqualError(t, response.Validate(), test.want)
		})
	}
}

// The open tier's whole turn is a call with nothing said: the sentence comes
// after the tools have run, so a response with no text is a mistake only when
// there is no call in it either.
func TestAConversationIsAResponseEvenBeforeItSaysAnything(t *testing.T) {
	hash := strings.Repeat("a", 64)
	response := &contract.ModelResponse{
		RequestID:     "req-1",
		Task:          contract.ModelTaskLookup,
		Provider:      "ollama",
		Model:         "gpt-oss:20b",
		PromptSHA256:  hash,
		CompletedAt:   time.Date(2026, 12, 21, 18, 40, 12, 0, time.UTC),
		LatencyMillis: 8120,
		ToolCalls:     []contract.ModelToolCall{{Name: "read_runway_in_use"}},
		Thinking:      "The catalogue had nothing, so I will look it up.",
	}
	assert.NoError(t, response.Validate())

	// A turn with no call and no words is nothing at all.
	response.ToolCalls = nil
	assert.EqualError(t, response.Validate(), "atc contract: model response text is required")
}

// The tasks are the prompts that exist. A role asking for one that is not on
// the list is a role asking a model service for a prompt nobody wrote.
func TestOnlyATaskThatHasAPromptCanBeAskedFor(t *testing.T) {
	for _, task := range []contract.ModelTask{
		contract.ModelTaskJudge, contract.ModelTaskGenerate, contract.ModelTaskReadback,
		contract.ModelTaskAnswer, contract.ModelTaskSector, contract.ModelTaskExplain,
		contract.ModelTaskLookup,
	} {
		assert.NoError(t, task.Validate())
	}

	// A near miss is a miss: the prompt a role is handed is looked up by the
	// task exactly, so a role spelling the same task differently asks for
	// nothing rather than for the prompt it meant.
	for _, task := range []contract.ModelTask{"", "read-back", "LOOKUP", "judge generate", "explain ", " readback"} {
		assert.ErrorContains(t, task.Validate(), "unknown model task")
	}
}
