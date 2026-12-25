package contract_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A request has to carry every field the debug log needs to trace it
// afterwards, and is refused before it is sent if one is missing.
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
			// The position has to be a known role.
			name:   "a position that is not one",
			break_: func(request *contract.ModelRequest) { request.Role = "area 51" },
			want:   `atc contract: unknown controller role "area 51"`,
		}, {
			// The task selects the prompt and is how the log is read.
			name:   "a task nobody wrote a prompt for",
			break_: func(request *contract.ModelRequest) { request.Task = "generate " },
			want:   `atc contract: unknown model task "generate "`,
		}, {
			// The prompt version tells which wording produced a bad answer.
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

// A response has to be traceable to the prompt that produced it.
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
			// A hash is sixty-four hex characters.
			name:   "a hash that is not a hash",
			break_: func(response *contract.ModelResponse) { response.PromptSHA256 = "a3f1" },
			want:   "atc contract: model response prompt hash is invalid",
		}, {
			// Without a time the latency cannot be checked.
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

// A tool call comes back before any words do, so a response with no text is a
// mistake only when it has no call either.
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

// The tasks are the prompts that exist.
func TestOnlyATaskThatHasAPromptCanBeAskedFor(t *testing.T) {
	for _, task := range []contract.ModelTask{
		contract.ModelTaskJudge, contract.ModelTaskGenerate, contract.ModelTaskReadback,
		contract.ModelTaskAnswer, contract.ModelTaskSector, contract.ModelTaskExplain,
		contract.ModelTaskLookup,
	} {
		assert.NoError(t, task.Validate())
	}

	// Tasks match exactly, so a near miss is unknown.
	for _, task := range []contract.ModelTask{"", "read-back", "LOOKUP", "judge generate", "explain ", " readback"} {
		assert.ErrorContains(t, task.Validate(), "unknown model task")
	}
}
