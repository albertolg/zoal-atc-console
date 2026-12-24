package llm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// copilot is GitHub's Copilot CLI, through its non-interactive mode.
type copilot struct{}

func (*copilot) name() string  { return ProviderCopilot }
func (*copilot) login() string { return "copilot login" }

// command gives the call a home of its own, so the person's instructions,
// plugins and servers are left out and the session Copilot always writes goes
// with the directory rather than into the list they resume from. The login is
// in the system's keychain and not in the home; where there is no keychain,
// COPILOT_GITHUB_TOKEN carries it.
func (*copilot) command(dir, model, effort, prompt string) (invocation, error) {
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		return invocation{}, fmt.Errorf("make its home: %w", err)
	}
	args := []string{
		"--silent", "--output-format", "json", "--stream", "off", "--no-color",
		"--no-custom-instructions", "--disable-builtin-mcps", "--no-auto-update", "--no-ask-user",
		// The only tools there are: none.
		"--available-tools=",
	}
	if effort != "" {
		args = append(args, "--reasoning-effort", effort)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return invocation{
		args: args, env: []string{"COPILOT_HOME=" + home},
		stdin: cliInstructions + "\n\n" + prompt,
	}, nil
}

func (*copilot) read(line []byte, into *reply) bool {
	var event struct {
		Type     string `json:"type"`
		ExitCode *int   `json:"exitCode"`
		Data     struct {
			Content      string `json:"content"`
			Model        string `json:"model"`
			Message      string `json:"message"`
			ToolRequests []struct {
				Name string `json:"name"`
			} `json:"toolRequests"`
		} `json:"data"`
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	switch {
	case event.Type == "assistant.message":
		into.text, into.model = event.Data.Content, event.Data.Model
		for _, request := range event.Data.ToolRequests {
			into.acted = request.Name
		}
	case event.Type == "assistant.reasoning":
		into.thinking = event.Data.Content
	case strings.HasPrefix(event.Type, "tool."):
		into.acted = event.Type
	case event.Type == "session.error":
		into.failure = event.Data.Message
	case event.Type == "result":
		into.finished = event.ExitCode != nil && *event.ExitCode == 0
	default:
		return false
	}
	return true
}
