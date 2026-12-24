package llm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	// maxCLIOutputBytes bounds what one call may print.
	maxCLIOutputBytes = 4 << 20
	// cliExit is how long a call's output is waited for once it was stopped.
	cliExit = 2 * time.Second

	// A CLI offers a reasoning effort where Ollama offers think on or off, and
	// takes no token budget, so a call is bounded by its deadline alone.
	quickEffort   = "low"
	carefulEffort = "medium"
)

// cliInstructions stand in front of every prompt. These programs are coding
// agents and assume a workspace and a person to work with; here there is
// neither, only a prompt that is already complete.
const cliInstructions = `You are the language model inside another program. The request is complete, and everything you may use is written in it, including any tools it describes and how to call them. There is no workspace, file or shell besides, and nobody to ask, and any AGENTS.md instructions are about other work. Reply with exactly what the request asks for and nothing before or after it.`

// CLIConfig is one coding agent's command line.
type CLIConfig struct {
	// Program is the executable; empty finds the CLI by its own name on PATH.
	Program string
	// Model is passed to the CLI; empty leaves its own default.
	Model string
}

// CLI asks a coding agent's command line, already logged in on this machine,
// the questions Ollama is asked over HTTP: one process per call, the prompt on
// its stdin and the completion read from the events it prints.
//
// What it starts is an agent with a shell, and the prompt carries whatever a
// pilot said. Told only to keep to a read-only sandbox, Codex read a file
// outside its directory because the prompt asked. So each agent is started
// with its tools removed, and a reply from one that used a tool anyway is
// refused. Each call runs in an empty directory of its own that is deleted
// afterwards, because prompts and transcripts are kept nowhere but the log.
type CLI struct {
	agent   agent
	program string
	model   string
	// effortless records that the model takes no reasoning effort, learned
	// from the refusal, as Ollama's unconstrained is.
	effortless atomic.Bool
}

// NewCodex asks OpenAI's Codex CLI.
func NewCodex(cfg CLIConfig) (*CLI, error) { return newCLI(&codex{}, cfg) }

// NewCopilot asks GitHub's Copilot CLI.
func NewCopilot(cfg CLIConfig) (*CLI, error) { return newCLI(&copilot{}, cfg) }

func newCLI(agent agent, cfg CLIConfig) (*CLI, error) {
	program := strings.TrimSpace(cfg.Program)
	if program == "" {
		program = agent.name()
	}
	found, err := exec.LookPath(program)
	if err != nil {
		return nil, fmt.Errorf("model %s: the CLI is not installed here: %w", agent.name(), err)
	}
	return &CLI{agent: agent, program: found, model: strings.TrimSpace(cfg.Model)}, nil
}

// agent is what differs between one coding agent's CLI and another's.
type agent interface {
	name() string
	// login is what a person runs to log it in.
	login() string
	// command is one call with every tool removed. dir is the call's own.
	command(dir, model, effort, prompt string) (invocation, error)
	// read takes one line of output into the reply, and reports whether the
	// line is worth keeping for the log.
	read(line []byte, into *reply) bool
}

// invocation is how one call is started.
type invocation struct {
	args  []string
	env   []string
	stdin string
}

// reply is what one call's events amounted to.
type reply struct {
	text, thinking, model string
	// finished is the agent saying its turn ended well. Without it the text is
	// a sentence that was cut off, or no answer at all.
	finished bool
	// failure is the agent's last complaint. One that then finishes has
	// recovered from it, as Codex does when its connection drops.
	failure string
	// acted names a tool the agent used, which it was started without.
	acted string
}

func (c *CLI) Name() string { return c.agent.name() }

// Ready asks one small question, which is the only way to tell a CLI that is
// logged in, and whose account has the model, from one that is not.
func (c *CLI) Ready(ctx context.Context) error {
	if _, err := c.Generate(ctx, contract.ModelTaskJudge, readinessPrompt); err != nil {
		return fmt.Errorf("%w (if it is logged out, run: %s)", err, c.agent.login())
	}
	return nil
}

func (c *CLI) Generate(ctx context.Context, task contract.ModelTask, prompt string) (ProviderResult, error) {
	effort := quickEffort
	if decodings[task].think {
		effort = carefulEffort
	}
	if c.effortless.Load() {
		effort = ""
	}
	result, err := c.call(ctx, prompt, effort)
	if err != nil && effort != "" && ctx.Err() == nil && strings.Contains(err.Error(), "reasoning effort") {
		c.effortless.Store(true)
		return c.call(ctx, prompt, "")
	}
	return result, err
}

// Chat is one turn of a conversation with tools. The CLIs take a prompt and
// not turns, so the conversation is written out and a tool call is asked for
// as an object (conversation.go).
func (c *CLI) Chat(ctx context.Context, task contract.ModelTask, conversation contract.ModelConversation) (ProviderResult, error) {
	prompt, err := writeConversation(conversation)
	if err != nil {
		return ProviderResult{}, fmt.Errorf("model %s: %w", c.Name(), err)
	}
	result, err := c.Generate(ctx, task, prompt)
	if err != nil {
		return ProviderResult{}, err
	}
	if len(conversation.Tools) > 0 {
		if calls := readToolCalls(result.Text); len(calls) > 0 {
			result.Text, result.ToolCalls = "", calls
		}
	}
	return result, nil
}

// call runs the CLI once.
func (c *CLI) call(ctx context.Context, prompt, effort string) (ProviderResult, error) {
	name := c.Name()
	dir, err := os.MkdirTemp("", "zoal-atc-"+name+"-")
	if err != nil {
		return ProviderResult{}, fmt.Errorf("model %s: %w", name, err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	asked, err := c.agent.command(dir, c.model, effort, prompt)
	if err != nil {
		return ProviderResult{}, fmt.Errorf("model %s: %w", name, err)
	}

	running, stop := context.WithCancel(ctx)
	defer stop()
	stdout, stderr := &bounded{full: stop}, &bounded{full: stop}
	cmd := exec.CommandContext(running, c.program, asked.args...)
	cmd.Dir = dir
	cmd.Env = append(withoutConsoleSettings(os.Environ()), asked.env...)
	cmd.Stdin = strings.NewReader(asked.stdin)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = cliExit
	stopWithChildren(cmd)
	// How it exited says less than its own events do: one that finished its
	// turn and left something holding its output has still answered.
	runErr := cmd.Run()

	if err := ctx.Err(); err != nil {
		return ProviderResult{}, fmt.Errorf("model %s: %w", name, err)
	}
	said, raw := c.read(stdout.printed.Bytes())
	switch {
	case running.Err() != nil:
		return ProviderResult{}, fmt.Errorf("model %s: the CLI printed more than %d bytes", name, maxCLIOutputBytes)
	case said.acted != "":
		return ProviderResult{}, fmt.Errorf("model %s: reply refused: the CLI used a tool (%s)", name, said.acted)
	case !said.finished:
		return ProviderResult{}, fmt.Errorf("model %s: %s", name, complaint(said, stderr.printed.String(), runErr))
	case strings.TrimSpace(said.text) == "":
		return ProviderResult{}, fmt.Errorf("model %s: empty completion", name)
	}
	model := said.model
	if model == "" {
		model = c.model
	}
	if model == "" {
		model = "default"
	}
	return ProviderResult{Text: said.text, Raw: raw, Model: model, Thinking: said.thinking}, nil
}

// read puts the printed events together.
func (c *CLI) read(output []byte) (reply, string) {
	var said reply
	var kept strings.Builder
	lines := bufio.NewScanner(bytes.NewReader(output))
	lines.Buffer(nil, maxCLIOutputBytes+1)
	for lines.Scan() {
		if c.agent.read(lines.Bytes(), &said) {
			kept.Write(lines.Bytes())
			kept.WriteByte('\n')
		}
	}
	return said, kept.String()
}

// complaint is why a call gave no answer, in the CLI's own words where it had
// any.
func complaint(said reply, stderr string, err error) string {
	if said.failure != "" {
		return said.failure
	}
	if stderr = strings.TrimSpace(stderr); stderr != "" {
		return stderr[max(0, len(stderr)-500):]
	}
	if err != nil {
		return err.Error()
	}
	return "the CLI stopped before it finished"
}

// withoutConsoleSettings drops the console's own variables, which hold its
// tokens and are nothing to the CLI.
func withoutConsoleSettings(environment []string) []string {
	kept := make([]string, 0, len(environment))
	for _, variable := range environment {
		if !strings.HasPrefix(variable, "ZOAL_ATC_") {
			kept = append(kept, variable)
		}
	}
	return kept
}

// bounded holds what a process prints, and stops the process once that is more
// than maxCLIOutputBytes. The buffer is a field and not embedded: embedded, its
// ReadFrom is what os/exec copies with, and no limit on Write is ever reached.
type bounded struct {
	printed bytes.Buffer
	full    func()
}

func (b *bounded) Write(p []byte) (int, error) {
	if b.printed.Len()+len(p) > maxCLIOutputBytes {
		b.full()
		return 0, errors.New("output limit reached")
	}
	return b.printed.Write(p)
}
