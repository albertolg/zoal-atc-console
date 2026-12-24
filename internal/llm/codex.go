package llm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

// codex is OpenAI's Codex CLI, through `codex exec --json`.
type codex struct{}

// codexTools are the features that give Codex something to act with. One a
// later release no longer knows is an error that names it, at startup: better
// than finding out that a renamed shell was left on.
//
// code_mode_host is the one that matters most. The current models reach every
// other tool through it, and without it each attempt fails closed.
var codexTools = []string{
	"code_mode_host", "shell_tool", "unified_exec", "view_image", "image_generation",
	"apps", "plugins", "hooks", "browser_use", "computer_use", "goals", "sleep_tool",
}

func (*codex) name() string  { return ProviderCodex }
func (*codex) login() string { return "codex login" }

// command leaves out the person's own configuration, which is for their coding
// and may name another provider altogether, but not their login. A global
// AGENTS.md is read from beside the login and cannot be left out; the
// instructions say it is about other work.
func (*codex) command(dir, model, effort, prompt string) (invocation, error) {
	instructions := filepath.Join(dir, "instructions.md")
	if err := os.WriteFile(instructions, []byte(cliInstructions), 0o600); err != nil {
		return invocation{}, fmt.Errorf("write instructions: %w", err)
	}
	args := []string{
		"exec", "--json", "--color", "never", "--ephemeral", "--skip-git-repo-check",
		"--ignore-user-config", "--ignore-rules", "--sandbox", "read-only",
	}
	for _, tool := range codexTools {
		args = append(args, "--disable", tool)
	}
	settings := []string{
		"model_instructions_file=" + strconv.Quote(instructions),
		`web_search="disabled"`,
		"agents.enabled=false",
		"project_doc_max_bytes=0",
		"skills.include_instructions=false",
		"include_apps_instructions=false",
		"include_collaboration_mode_instructions=false",
		"include_environment_context=false",
		"include_permissions_instructions=false",
	}
	if effort != "" {
		settings = append(settings, "model_reasoning_effort="+strconv.Quote(effort))
	}
	for _, setting := range settings {
		args = append(args, "-c", setting)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return invocation{args: append(args, "-"), stdin: prompt}, nil
}

func (*codex) read(line []byte, into *reply) bool {
	var event struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
		Item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"item"`
	}
	if json.Unmarshal(line, &event) != nil {
		return false
	}
	switch event.Type {
	case "item.started", "item.updated", "item.completed":
		switch event.Item.Type {
		case "agent_message":
			into.text = event.Item.Text
		case "reasoning":
			into.thinking = event.Item.Text
		case "error":
			// A warning: every call is told that code mode is off.
		default:
			into.acted = event.Item.Type
		}
	case "turn.completed":
		into.finished = true
	case "turn.failed":
		into.failure = event.Error.Message
	case "error":
		into.failure = event.Message
	default:
		return false
	}
	return true
}
