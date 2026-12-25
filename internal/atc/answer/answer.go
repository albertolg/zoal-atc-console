// Package answer asks one question for every controller: of the facts this
// position holds, which was the pilot asking for? It answers valid questions
// that are on no controller's intent list, where "say again" would wrongly tell
// the pilot their words did not arrive.
//
// The question is shared because it holds no role vocabulary. It is handed an
// enumeration of keys and a transmission and returns the keys that were named.
// It does not know what a key means, and it cannot authorize anything.
//
// The role owns everything else: which facts go on the sheet, how each is said
// on the radio, whether to ask at all, and the values. This package returns the
// key and the role looks the value up, so nothing a model wrote is read out as
// a value.
package answer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PromptVersion changes whenever the prompt does, so a console does not serve a
// cached answer to a different question.
const PromptVersion = "answer-v2"

// ContextPromptVersion is the same question asked with the flight's situation
// beside it. It is a different prompt, so it is a different version.
const ContextPromptVersion = "answer-v3-context"

// LookupPromptVersion is the question asked with lookups beside the facts.
const LookupPromptVersion = "answer-v4-lookups"

// minimumConfidence is the gate below which the model's answer is not used. It
// matches the intent judges' 0.65 rather than the readback's 0.7, because an
// answer is advisory and authorizes nothing: the worst case is reading out a
// fact the pilot did not ask for.
const minimumConfidence = 0.65

// maxFacts bounds how many facts one answer may name. A transmission asking for
// more than three is probably several run together by the transcriber, and a
// longer answer would hold the frequency.
const maxFacts = 3

// Fact is one thing a role can say, offered to the model by key.
//
// Detail is the current value, a unit, or "none published". The model is shown
// it because a key alone is often not enough to recognise a question: "are we
// above the transition" needs both numbers. It is never spoken.
type Fact struct {
	Key    string
	Detail string
}

// Result is what the question concluded. Not knowing what the pilot wanted is a
// separate outcome from knowing that this position does not hold it.
type Result string

const (
	// Answered the pilot asked about facts on the sheet. Keys names them.
	Answered Result = "answered"
	// Elsewhere the model placed the request and it is not on the sheet.
	// Reason is its own words about what they wanted, for the role's record
	// and never for the radio.
	Elsewhere Result = "elsewhere"
	// Unanswered the console does not know: the provider failed, or its answer
	// was unreadable, unfinished or below the gate. The role owns what to say,
	// and the safe answer is to ask the pilot for their request.
	Unanswered Result = "unanswered"
)

// Request is one answering question.
type Request struct {
	Model contract.LanguageModel
	Role  contract.Role
	// Facts is what this position can say, in the order the role wants them
	// offered. An empty sheet is an error rather than an Unanswered: a role
	// with nothing to offer should not be asking.
	Facts []Fact
	// Input carries the transmission that could not be classified.
	Input contract.Input
	// StateVersion separates two questions asked about one input across a
	// retry, so a reclaimed turn reuses the cached answer and a turn asked
	// against changed state does not.
	StateVersion uint64
	// Situation is what else is known about the flight: the exchanges before
	// this one, and optionally the aircraft and its filed plan. It is context
	// for reading the pilot and never a source of a value. Nil leaves it out of
	// the prompt.
	Situation *Situation
	// Lookups are what this position can find out, beyond the facts it holds.
	// None leaves them out of the prompt.
	Lookups []Lookup
}

// Answer is the reading, with enough of it to record what happened.
//
// Keys holds only keys the role offered. A key the model invented is dropped,
// because the role would have no value for it.
type Answer struct {
	Result Result
	Keys   []string
	// Calls are the lookups chosen, every argument inside the role's domain.
	Calls      []Call
	Reason     string
	Confidence float64
}

// Answered reports whether there is anything to speak. Callers use it rather
// than testing the slices, so that Unanswered is not mistaken for an empty
// Answered.
func (a *Answer) Answered() bool {
	return a.Result == Answered && (len(a.Keys) > 0 || len(a.Calls) > 0)
}

// Ask puts the transmission and the sheet to the model.
//
// Nothing the model did is an error: a provider that failed and an answer that
// was unparseable, unfinished or below the gate are all Unanswered, so a role
// writes that branch once. An error means the question could not be asked at
// all.
func Ask(ctx context.Context, request Request) (Answer, error) {
	if request.Model == nil {
		return Answer{}, fmt.Errorf("answer: language model is not configured")
	}
	if request.Input.Transcript == nil {
		return Answer{}, fmt.Errorf("answer: input carries no transcript")
	}
	if strings.TrimSpace(request.Input.Transcript.Text) == "" {
		return Answer{}, fmt.Errorf("answer: transcript has no words in it")
	}
	// A seat with lookups and no facts can still answer. One with neither
	// should not be asking.
	offered := map[string]Fact{}
	if len(request.Facts) > 0 || len(request.Lookups) == 0 {
		var err error
		if offered, err = sheet(request.Facts); err != nil {
			return Answer{}, err
		}
	}
	lookups, err := catalogue(request.Lookups, offered)
	if err != nil {
		return Answer{}, err
	}

	response, err := request.Model.Invoke(ctx, contract.ModelRequest{
		ID: fmt.Sprintf("%s:%s:answer:%d",
			request.Input.EventID, request.Role, request.StateVersion),
		Role: request.Role, Task: contract.ModelTaskAnswer,
		PromptVersion: version(request.Situation, request.Lookups),
		Prompt:        compose(offered, *request.Input.Transcript, request.Situation, request.Lookups),
		Transcript:    request.Input.Transcript.Text,
	})
	if err != nil {
		return Answer{Result: Unanswered}, nil
	}
	return parse(response.Text, offered, lookups), nil
}

func version(situation *Situation, lookups []Lookup) string {
	if len(lookups) > 0 {
		return LookupPromptVersion
	}
	if situation == nil {
		return PromptVersion
	}
	return ContextPromptVersion
}

// sheet checks the enumeration a role offered. Keys must be present and
// distinct, because the role looks a value up by the key that comes back.
func sheet(facts []Fact) (map[string]Fact, error) {
	if len(facts) == 0 {
		return nil, fmt.Errorf("answer: no facts were offered to answer from")
	}
	offered := make(map[string]Fact, len(facts))
	for _, fact := range facts {
		key := strings.TrimSpace(fact.Key)
		if key == "" {
			return nil, fmt.Errorf("answer: a fact was offered with no key")
		}
		if _, already := offered[key]; already {
			return nil, fmt.Errorf("answer: fact %q was offered twice", key)
		}
		offered[key] = Fact{Key: key, Detail: strings.TrimSpace(fact.Detail)}
	}
	return offered, nil
}

// keep filters the model's list down to keys that were offered, without
// duplicates. The model's order is kept, since that is the order the pilot
// asked in.
func keep(named []string, offered map[string]Fact, lookups map[string]Lookup) ([]string, []Call) {
	var kept []string
	var calls []Call
	seen := map[string]bool{}
	for _, name := range named {
		// A lookup first, because its arguments come after a colon and a
		// fact's glued value does too: the key before the colon says which.
		// Fact and lookup keys are disjoint, so the order decides nothing else.
		if chosen, ok := call(name, lookups); ok {
			if !seen[chosen.String()] {
				seen[chosen.String()] = true
				calls = append(calls, chosen)
			}
		} else if key, ok := match(name, offered); ok && !seen[key] {
			seen[key] = true
			kept = append(kept, key)
		}
		if len(kept)+len(calls) == maxFacts {
			break
		}
	}
	return kept, calls
}

// match finds the offered key a model's name refers to.
//
// Models often return the value with the key, "transition_altitude_ft: 18000"
// for `transition_altitude_ft`, so only the part before a colon is read. The
// part after it is a value the model wrote and is discarded: the role looks the
// value up itself.
func match(name string, offered map[string]Fact) (string, bool) {
	name = strings.TrimSpace(name)
	if cut := strings.IndexByte(name, ':'); cut >= 0 {
		name = strings.TrimSpace(name[:cut])
	}
	if name == "" {
		return "", false
	}
	if _, ok := offered[name]; ok {
		return name, true
	}
	// A second pass ignores case and separators, for a model that wrote the key
	// in capitals or with spaces for underscores. A name matching more than one
	// offered key is ambiguous and matches none.
	var found string
	for key := range offered {
		if !sameKey(key, name) {
			continue
		}
		if found != "" {
			return "", false
		}
		found = key
	}
	return found, found != ""
}

func sameKey(left, right string) bool { return strings.EqualFold(flatten(left), flatten(right)) }

func flatten(key string) string {
	var out strings.Builder
	for _, char := range key {
		switch char {
		case ' ', '_', '-', '.':
			continue
		default:
			out.WriteRune(char)
		}
	}
	return out.String()
}

// orderedKeys is the sheet in a stable order, so that one set of facts always
// builds the same prompt and the completion cache can hit.
func orderedKeys(offered map[string]Fact) []string {
	keys := make([]string, 0, len(offered))
	for key := range offered {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
