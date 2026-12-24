// Package answer asks one question, for every controller, in the same words:
// of the facts this position holds, which one was the pilot asking for?
//
// It is the second question this console shares, and it is shared for the same
// reason the readback comparison is rather than by family resemblance. A role's
// intent list is its own because each seat hears a different set of things —
// Tower's "going around" means nothing to Delivery. This is the opposite: it is
// handed an enumeration of keys and a transmission, and it returns which of
// those keys were named. It never learns what a key means, it has no slots to
// fill, and it cannot authorize anything, because keys are all it returns.
//
// It exists because of what a pilot actually sounds like. Between the
// procedural exchanges a controller is built for, a real frequency carries
// questions that are perfectly valid aviation and are not on anybody's intent
// list — where the level came from, who they talk to next, whether the number
// they wrote down is the one that was said. Every role answered all of it with
// "say again", which is the one answer that is false: it says the words did not
// arrive, so the pilot repeats them, and gets it again.
//
// What each role owns is everything role-shaped. Which facts go on the sheet is
// the role's, because they are its facts. What each one sounds like on the radio
// is the role's, because phraseology is. Whether to ask at all is the role's.
// And the values are the role's: this package returns the key and the role looks
// the value up, so nothing a model wrote is ever read onto a radio.
package answer

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PromptVersion changes whenever the prompt does, so a console does not serve a
// cached answer that was reached by asking a different question.
const PromptVersion = "answer-v2"

// ContextPromptVersion is the same question asked with the flight's situation
// beside it. It is a different prompt, so it is a different version.
const ContextPromptVersion = "answer-v3-context"

// LookupPromptVersion is the question asked with lookups beside the facts.
const LookupPromptVersion = "answer-v4-lookups"

// minimumConfidence is the gate below which the model's answer is not used.
//
// Lower than the readback's 0.7 and the same as the intent judges' 0.65,
// because the cost of being wrong here is the cost of a misread intent rather
// than of a misread clearance: every answer this produces is an advisory that
// authorizes nothing, and the worst case is a controller reading out a fact the
// pilot did not ask for. That is a wasted transmission, not a clearance
// nobody checked.
const minimumConfidence = 0.65

// maxFacts bounds how many facts one answer may name.
//
// Three. A pilot asking about more than three things in one breath is a
// transcription that has run together, and a controller answering a list of
// them is a controller holding the frequency. It is also the bound that keeps
// this from becoming a way to read the whole sheet out loud.
const maxFacts = 3

// Fact is one thing a role can say, offered to the model by key.
//
// Detail is what the role would say about it, in whatever form is useful for
// deciding whether it is what the pilot wanted — a value, a unit, or "none
// published". It is shown to the model because a key alone is often not enough
// to recognise a question: "is the altimeter still two niner niner two" is
// about `altimeter` whatever its value, but "are we above the transition" needs
// both numbers to be a question anybody can place.
//
// It is never spoken. The role holds the words; this holds enough to choose.
type Fact struct {
	Key    string
	Detail string
}

// Result is what the question concluded. Three outcomes and not two, for the
// same reason the readback has three: a provider that failed, an answer that
// would not parse, an answer below the gate and an answer the provider never
// finished are all the same fact — the console does not know what they wanted —
// and that is not the same as knowing they wanted nothing this position holds.
type Result string

const (
	// Answered the pilot asked about facts on the sheet. Keys names them.
	Answered Result = "answered"
	// Elsewhere the model placed the request and it is not on the sheet.
	// Reason is its own words about what they wanted, for the role's record
	// and never for the radio.
	Elsewhere Result = "elsewhere"
	// Unanswered the console does not know. The role owns what to say, and
	// the safe answer is to ask the pilot for their request rather than to
	// decide what it was.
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
	// this one, and optionally the aircraft and its filed plan. Nil asks the
	// question exactly as it was asked before situations existed. It is context
	// for reading the pilot and never a source of a value.
	Situation *Situation
	// Lookups are what this position can find out, beyond the facts it holds.
	// None asks the question exactly as it was asked before lookups existed.
	Lookups []Lookup
}

// Answer is the reading, with enough of it to record what happened.
//
// Keys are the role's own keys, filtered to the ones it actually offered. A key
// the model invented is dropped rather than passed on, because a role looking
// up a key it never put on the sheet finds nothing and a role that trusted the
// list would have to handle a fact that does not exist.
type Answer struct {
	Result Result
	Keys   []string
	// Calls are the lookups chosen, every argument inside the role's domain.
	Calls      []Call
	Reason     string
	Confidence float64
}

// Answered reports facts to speak, and is the only answer that produces any.
// Written as a method so no caller can accidentally treat Unanswered as an
// empty Answered by testing the slice.
func (a *Answer) Answered() bool {
	return a.Result == Answered && (len(a.Keys) > 0 || len(a.Calls) > 0)
}

// Ask puts the transmission and the sheet to the model.
//
// Like the readback check, it never returns an error for anything the model
// did: a provider that failed, an unparseable answer, one below the gate and
// one the provider did not finish are all Unanswered, because they are one
// fact and a role should not have to write that branch four times. An error
// means the caller asked a question that cannot be asked at all.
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
	// A seat with lookups and no fact of its own can still answer: it has
	// things to find out. One with neither should not be asking.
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

// sheet checks the enumeration a role offered.
//
// Keys have to be present and distinct, because they are what comes back and a
// role looks a value up by them. Two facts under one key would make the answer
// ambiguous in a way nothing downstream could detect.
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

// keep filters the model's list down to keys that were actually offered.
//
// Order follows the model's, since that is the order it read the question in
// and therefore the order the pilot asked. Duplicates collapse: a model naming
// one fact twice has still named one fact.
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
// Tolerant in exactly one direction and for a measured reason: asked for keys,
// the model returns the value glued to the key it was asked for —
// "transition_altitude_ft: 18000" for `transition_altitude_ft`. So the part
// before a colon is taken, and compared without case or the spacing a model
// puts in. What is never taken is the part after it. That half is a value the
// model wrote, and the whole point of returning keys is that the role looks the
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
	// A second pass, case- and separator-insensitively, for a model that wrote
	// the key back in prose capitals or with the underscores turned to spaces.
	// Resolved only when exactly one offered key matches: an ambiguous name is
	// not a fact anybody identified.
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

// orderedKeys is the sheet in a stable order, so the prompt for one set of
// facts is one prompt and the completion cache is not defeated by map order.
func orderedKeys(offered map[string]Fact) []string {
	keys := make([]string, 0, len(offered))
	for key := range offered {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
