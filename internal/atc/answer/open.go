package answer

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The open tier (docs/architecture/lookups.md, tier 2).
//
// The catalogue answers what somebody listed. A pilot asks more than that, so
// when the catalogue found nothing and the explanation said the question is
// one this seat could find out, the model is given open, read-only tools and
// looks around the way a controller with a spare minute would: it calls them,
// reads what comes back, and writes one sentence.
//
// That sentence is the one place in this console where the model's words reach
// a radio, and only through a deterministic check (Grounded): every number in
// it came back from a tool in this conversation, it carries no instruction or
// clearance word, it names no aircraft, and it is short. A sentence that fails
// is not repaired. The pilot hears the "unable" they would have heard anyway,
// and the question is recorded as one the catalogue should learn.
//
// What this package owns is the loop and the check. Which tools a seat offers,
// what each reads, and whether to ask at all are the role's.

const (
	// OpenPromptVersion changes whenever the open tier's prompt does.
	OpenPromptVersion = "open-v2"
	// openDeadline bounds the whole loop, every round of it: what the pilot
	// waits through is the total.
	openDeadline = 90 * time.Second
	// openRounds bounds the conversation. The last round is offered no tools,
	// which is what forces an answer.
	openRounds = 3
	// openConfidence is the gate on the sentence.
	openConfidence = 0.65
	// openWords bounds the sentence. The voice takes time to say one, and a
	// long one is the model talking rather than answering.
	openWords = 25
)

// Tool is one read-only thing the open tier may call.
type Tool struct {
	Name   string
	Detail string
	Params []Param
	// Run reads the value. It returns what the model is shown, or false where
	// there is nothing to read — an airport with no observation — which the
	// model is told plainly.
	Run func(args map[string]string) (string, bool)
	// Async is a tool whose answer comes on a later activation: another
	// position, the aircraft. Calling one stops the loop and returns its
	// state with the call pending (OpenAnswer.Waiting); the role sends the
	// request, and Resume carries the conversation on with the answer. Run is
	// not called.
	Async bool
}

// Param is one argument a tool takes. Values, when set, is the closed set it
// is taken from; otherwise the tool's own Run decides what it recognises.
type Param struct {
	Name   string
	Detail string
	Values []string
}

// OpenRequest is one open question.
type OpenRequest struct {
	Model contract.LanguageModel
	Role  contract.Role
	Tools []Tool
	// Said is the pilot's transmission, Wanted the answer's description of it.
	Said, Wanted string
	Situation    Situation
	// Callsign is the aircraft's, written and spoken, so the sentence can be
	// refused for naming it: the role puts the callsign in front.
	Callsign []string
	// ID is the question's stable identity; each round extends it.
	ID string
}

// Ground is one tool call and what it returned, as the sentence is checked
// against and as it is recorded.
type Ground struct {
	Tool   string            `json:"tool"`
	Args   map[string]string `json:"args,omitempty"`
	Result string            `json:"result,omitempty"`
	Found  bool              `json:"found"`
}

// OpenState is the conversation so far: everything needed to carry it on on a
// later activation, after a tool that has to wait. It is kept in the role's
// state with the question, so it is plain data.
type OpenState struct {
	ID       string                  `json:"id"`
	Said     string                  `json:"said"`
	Wanted   string                  `json:"wanted,omitempty"`
	Callsign []string                `json:"callsign,omitempty"`
	Messages []contract.ModelMessage `json:"messages"`
	Grounds  []Ground                `json:"grounds,omitempty"`
	Asked    map[string]string       `json:"asked,omitempty"`
	Round    int                     `json:"round"`
	// SpentMillis is model time across every activation, which is what the
	// tier's deadline bounds; the wait for a reply has a bound of its own.
	SpentMillis int64        `json:"spent_ms"`
	Pending     *PendingCall `json:"pending,omitempty"`
}

// PendingCall is the call the conversation is waiting on.
type PendingCall struct {
	// ID names the call, so its reply can be told from a stale one.
	ID   string            `json:"id"`
	Tool string            `json:"tool"`
	Args map[string]string `json:"args,omitempty"`
}

// OpenAnswer is the sentence, or why there is none.
type OpenAnswer struct {
	// Waiting is the conversation stopped on a tool that has to wait. Nothing
	// is said yet; the role sends the pending call and resumes on its answer.
	Waiting  *OpenState `json:"-"`
	Sentence string     `json:"sentence,omitempty"`
	Grounds  []Ground   `json:"grounds,omitempty"`
	// Refused is why nothing is said: the provider failed, the model found
	// nothing, or the sentence failed the check (and which part).
	Refused string `json:"refused,omitempty"`
	// Draft is the sentence as the model wrote it, kept for the record when it
	// was refused. Never spoken.
	Draft string `json:"draft,omitempty"`
}

// Said reports a sentence to speak.
func (a *OpenAnswer) Said() bool { return a.Sentence != "" }

// Open runs the open tier. Like Ask it returns no error for anything the model
// did; an error means a question that cannot be asked.
func Open(ctx context.Context, request OpenRequest) (OpenAnswer, error) {
	if request.Model == nil {
		return OpenAnswer{}, fmt.Errorf("answer: language model is not configured")
	}
	if strings.TrimSpace(request.Said) == "" {
		return OpenAnswer{}, fmt.Errorf("answer: nothing was said to look up")
	}
	if _, err := toolbox(request.Tools); err != nil {
		return OpenAnswer{}, err
	}
	state := OpenState{
		ID: request.ID, Said: request.Said, Wanted: request.Wanted, Callsign: request.Callsign,
		Messages: []contract.ModelMessage{
			{Role: "system", Content: openInstructions},
			{Role: "user", Content: openQuestion(request)},
		},
		Asked: map[string]string{},
	}
	return carry(ctx, request, state), nil
}

// Resume carries a waiting conversation on with the pending call's answer.
// found false is the call that never answered, which the model is told.
func Resume(ctx context.Context, request OpenRequest, state OpenState, result string, found bool) (OpenAnswer, error) {
	if request.Model == nil {
		return OpenAnswer{}, fmt.Errorf("answer: language model is not configured")
	}
	if state.Pending == nil {
		return OpenAnswer{}, fmt.Errorf("answer: no call is waiting to be resumed")
	}
	if _, err := toolbox(request.Tools); err != nil {
		return OpenAnswer{}, err
	}
	pending := *state.Pending
	state.Pending = nil
	if !found {
		result = "no answer"
	}
	if state.Asked == nil {
		state.Asked = map[string]string{}
	}
	state.Asked[callKey(pending.Tool, pending.Args)] = result
	state.Grounds = append(state.Grounds, Ground{Tool: pending.Tool, Args: pending.Args, Result: result, Found: found})
	state.Messages = append(state.Messages, contract.ModelMessage{Role: "tool", ToolName: pending.Tool, Content: result})
	return carry(ctx, request, state), nil
}

// carry runs rounds until the model answers, a tool has to wait, or the
// rounds or the model time run out.
func carry(ctx context.Context, request OpenRequest, state OpenState) OpenAnswer {
	tools, _ := toolbox(request.Tools)
	left := openDeadline - time.Duration(state.SpentMillis)*time.Millisecond
	if left <= 0 {
		return OpenAnswer{Grounds: state.Grounds, Refused: "deadline"}
	}
	ctx, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	for state.Round < openRounds {
		state.Round++
		offered := tools
		if state.Round == openRounds {
			// The last round is offered no tools, so it has to answer.
			offered = nil
			state.Messages = append(state.Messages, contract.ModelMessage{Role: "user",
				Content: "No more lookups. Reply now with the JSON object."})
		}
		started := time.Now()
		turn, err := converse(ctx, request.Model, request.Role, state, offered)
		state.SpentMillis += time.Since(started).Milliseconds()
		if err != nil {
			return OpenAnswer{Grounds: state.Grounds, Refused: "provider: " + err.Error()}
		}
		if len(turn.ToolCalls) == 0 {
			return conclude(turn.Text, state.Grounds, state.Callsign)
		}
		state.Messages = append(state.Messages, contract.ModelMessage{Role: "assistant",
			Content: turn.Text, Thinking: turn.Thinking, ToolCalls: turn.ToolCalls})
		for _, call := range turn.ToolCalls {
			tool, args, refusal := resolve(call, request.Tools)
			switch {
			case refusal != "":
				state.Messages = append(state.Messages, contract.ModelMessage{Role: "tool", ToolName: call.Name, Content: refusal})
			case tool.Async && state.Pending == nil:
				if previous, repeated := state.Asked[callKey(call.Name, args)]; repeated {
					state.Messages = append(state.Messages, contract.ModelMessage{Role: "tool", ToolName: call.Name,
						Content: "(already looked up) " + previous})
					continue
				}
				// Answered on a later activation; its result goes in when it comes.
				state.Pending = &PendingCall{ID: fmt.Sprintf("%s:call:%d", state.ID, state.Round), Tool: call.Name, Args: args}
			case tool.Async:
				state.Messages = append(state.Messages, contract.ModelMessage{Role: "tool", ToolName: call.Name,
					Content: "one call that has to wait at a time: ask again once the other is answered"})
			default:
				result, ground := run(*tool, args, state.Asked)
				if ground != nil {
					state.Grounds = append(state.Grounds, *ground)
				}
				state.Messages = append(state.Messages, contract.ModelMessage{Role: "tool", ToolName: call.Name, Content: result})
			}
		}
		if state.Pending != nil {
			waiting := state
			return OpenAnswer{Grounds: state.Grounds, Waiting: &waiting}
		}
	}
	return OpenAnswer{Grounds: state.Grounds, Refused: "no_answer_in_rounds"}
}

func converse(ctx context.Context, model contract.LanguageModel, role contract.Role, state OpenState,
	tools []contract.ModelTool) (contract.ModelResponse, error) {
	conversation := contract.ModelConversation{Messages: state.Messages, Tools: tools}
	encoded, _ := json.Marshal(conversation)
	return model.Invoke(ctx, contract.ModelRequest{
		ID:   fmt.Sprintf("%s:open:%d", state.ID, state.Round),
		Role: role, Task: contract.ModelTaskLookup, PromptVersion: OpenPromptVersion,
		Prompt: string(encoded), Transcript: state.Said, Conversation: &conversation,
	})
}

// resolve finds the tool a call names and reads its arguments against the
// tool's parameters. An unknown tool or a value outside its domain is a
// refusal the model is told, and runs nothing.
func resolve(call contract.ModelToolCall, tools []Tool) (*Tool, map[string]string, string) {
	var tool *Tool
	for i := range tools {
		if tools[i].Name == call.Name {
			tool = &tools[i]
		}
	}
	if tool == nil {
		return nil, nil, "no such lookup: " + call.Name
	}
	args := map[string]string{}
	for _, param := range tool.Params {
		value := ""
		if call.Arguments[param.Name] != nil {
			value = strings.TrimSpace(fmt.Sprint(call.Arguments[param.Name]))
		}
		if len(param.Values) > 0 {
			matched := ""
			for _, allowed := range param.Values {
				if strings.EqualFold(allowed, value) {
					matched = allowed
				}
			}
			if matched == "" {
				return nil, nil, fmt.Sprintf("%s must be one of %s", param.Name, strings.Join(param.Values, ", "))
			}
			value = matched
		}
		args[param.Name] = value
	}
	return tool, args, ""
}

// run executes one call. A repeated identical call gets its first result
// back, marked as a repeat.
func run(tool Tool, args map[string]string, asked map[string]string) (string, *Ground) {
	key := callKey(tool.Name, args)
	if previous, repeated := asked[key]; repeated {
		return "(already looked up) " + previous, nil
	}
	result, found := tool.Run(args)
	if !found {
		result = "nothing found"
	}
	asked[key] = result
	return result, &Ground{Tool: tool.Name, Args: args, Result: result, Found: found}
}

func callKey(name string, args map[string]string) string {
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := []string{name}
	for _, key := range keys {
		parts = append(parts, key+"="+strings.ToUpper(args[key]))
	}
	return strings.Join(parts, "|")
}

// spoken is the model's final reply.
type spoken struct {
	Say        string  `json:"say"`
	Confidence float64 `json:"confidence"`
}

func conclude(text string, grounds []Ground, callsign []string) OpenAnswer {
	reply, found := lastOf[spoken](text)
	switch {
	case !found:
		return OpenAnswer{Grounds: grounds, Refused: "unreadable"}
	case strings.TrimSpace(reply.Say) == "":
		return OpenAnswer{Grounds: grounds, Refused: "nothing_found"}
	case reply.Confidence < openConfidence || reply.Confidence > 1:
		return OpenAnswer{Grounds: grounds, Refused: "below_gate", Draft: reply.Say}
	}
	sentence := strings.TrimSpace(reply.Say)
	if why := Grounded(sentence, grounds, callsign); why != "" {
		return OpenAnswer{Grounds: grounds, Refused: why, Draft: sentence}
	}
	return OpenAnswer{Sentence: sentence, Grounds: grounds}
}

// authority are the words a controller instructs or clears with. A sentence
// carrying one is refused, because the open tier informs and never instructs:
// "expect" too, which is a promise. They are verbs: "speed" and "heading" are
// what a reading is about ("selected vertical speed is 1500 feet per minute"),
// and an instruction about either needs a verb on this list to be one.
var authority = []string{
	"climb", "descend", "turn", "fly", "cleared", "clearance", "contact", "squawk",
	"maintain", "proceed", "hold", "line up", "taxi", "expect", "cross", "report",
	"approved", "ident", "monitor", "deviate", "direct", "vector", "resume", "join",
	"cancel", "reduce", "increase", "land", "takeoff", "take off", "go around",
}

var (
	numbers = regexp.MustCompile(`\d+(?:[.,]\d+)*`)
	// spokenValue is a value read out in words: two digit words in a row ("two
	// niner eight eight"), or a word only radiotelephony uses for a digit.
	// Counting words alone — "two aircraft, one to the north" — are not one.
	spokenValue = regexp.MustCompile(`(?i)\b(zero|one|two|three|tree|four|five|fife|six|seven|eight|nine|niner)\s+(zero|one|two|three|tree|four|five|fife|six|seven|eight|nine|niner)\b|\b(niner|tree|fife)\b`)
)

// Grounded is the check a sentence passes before it may be said, and why it
// failed when it does not. Every number has to appear among the digits of a
// result a tool returned in this conversation; numbers written as words cannot
// be checked and are refused; no word of authority; no callsign; and short.
func Grounded(sentence string, grounds []Ground, callsign []string) string {
	words := strings.Fields(sentence)
	if len(words) == 0 {
		return "empty"
	}
	if len(words) > openWords {
		return "too_long"
	}
	lower := " " + strings.ToLower(sentence) + " "
	for _, word := range authority {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`).MatchString(lower) {
			return "authority:" + word
		}
	}
	for _, name := range callsign {
		name = strings.TrimSpace(name)
		if name != "" && strings.Contains(lower, strings.ToLower(name)) {
			return "names_the_aircraft"
		}
	}
	if spokenValue.MatchString(sentence) {
		return "numbers_in_words"
	}
	// A number is grounded when it is one a tool returned, whole: the same
	// token, or the same value (118.7 for 118.700, 81 for 081). Tools return
	// decoded text for this reason — a coded report's 24012G20KT holds a wind
	// speed no whole-number check can see, and one loose enough to find it
	// would find almost anything.
	returned := map[string]bool{}
	for _, ground := range grounds {
		if !ground.Found {
			continue
		}
		for _, token := range numbers.FindAllString(ground.Result, -1) {
			for _, form := range forms(token) {
				returned[form] = true
			}
		}
	}
	for _, number := range numbers.FindAllString(sentence, -1) {
		grounded := false
		for _, form := range forms(number) {
			grounded = grounded || returned[form]
		}
		if !grounded {
			return "ungrounded_number:" + number
		}
	}
	return ""
}

// forms are the ways one number can be written and still be the same number.
func forms(token string) []string {
	token = strings.TrimRight(token, ".,:")
	out := []string{token}
	if value, err := strconv.ParseFloat(strings.ReplaceAll(token, ",", ""), 64); err == nil {
		out = append(out, strconv.FormatFloat(value, 'f', -1, 64))
	}
	return out
}

func toolbox(tools []Tool) ([]contract.ModelTool, error) {
	if len(tools) == 0 {
		return nil, fmt.Errorf("answer: no tools were offered to look up with")
	}
	seen := map[string]bool{}
	out := make([]contract.ModelTool, 0, len(tools))
	for _, tool := range tools {
		name := strings.TrimSpace(tool.Name)
		if name == "" || (tool.Run == nil && !tool.Async) {
			return nil, fmt.Errorf("answer: a tool needs a name and something to run")
		}
		if seen[name] {
			return nil, fmt.Errorf("answer: tool %q was offered twice", name)
		}
		seen[name] = true
		properties := map[string]any{}
		var required []string
		for _, param := range tool.Params {
			property := map[string]any{"type": "string", "description": param.Detail}
			if len(param.Values) > 0 {
				property["enum"] = param.Values
			}
			properties[param.Name] = property
			required = append(required, param.Name)
		}
		schema, _ := json.Marshal(map[string]any{"type": "object", "properties": properties, "required": required})
		out = append(out, contract.ModelTool{Name: name, Description: tool.Detail, Parameters: schema})
	}
	return out, nil
}

func openQuestion(request OpenRequest) string {
	document := map[string]any{
		"position":         string(request.Role),
		"pilot_said":       strings.TrimSpace(request.Said),
		"recent_exchanges": exchanges(request.Situation.Recent),
	}
	if wanted := strings.TrimSpace(request.Wanted); wanted != "" {
		document["what_they_wanted"] = wanted
	}
	if own := request.Situation.Ownship; own != nil {
		document["aircraft"] = aircraft(*own)
	}
	if plan := request.Situation.Plan; plan != nil {
		document["flight_plan"] = filed(*plan)
	}
	encoded, _ := json.Marshal(document)
	return string(encoded)
}

// openInstructions is the whole of the open question. It names no position
// and no tool: those arrive per call.
const openInstructions = `You are a component inside an air traffic control position. A pilot asked for information
this position does not hold on its list, but it may be able to find it out with the lookup tools
you have, the way a controller with a spare minute looks at another display.

Use the tools to find what the pilot asked for. Call only tools that can answer it, with arguments
from the pilot's words, the aircraft and its flight plan. Do not repeat a call. When you have what
you need, or nothing can answer it, reply with exactly one JSON object and nothing else:
{"say":"","confidence":0.0}

Rules for "say":
- It is what the controller says to the pilot, after the callsign: one short sentence, at most 20
  words, giving the information asked for.
- Every number in it must come from a tool result, written as digits exactly as the tool gave them.
- It informs and never instructs. Never use words such as climb, descend, turn, heading, cleared,
  contact, squawk, maintain, proceed, hold, taxi, expect, report, direct or speed.
- Never name the aircraft or its callsign.
- To say who the aircraft talks to next, name the facility ("New York Center is next"), never with
  "contact": that word is the instruction to change frequency.
- If the tools could not answer the question, "say" is empty.
"confidence" is between 0 and 1 and is about whether the sentence answers what the pilot asked.`
