package answer

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The two transmissions around one answering question.
//
// A pilot this seat understood, with a request on no intent list, is stood by
// and answered on a later activation, because the answering call reasons and
// takes tens of seconds. Every seat does that the same way: the question it
// remembers, the timer that brings it back, the one wait for a newer
// transmission, and the answer held back one activation so that anything the
// pilot said meanwhile is heard first. That bookkeeping is here, once.
//
// What stays in the role is everything a pilot hears and everything that is a
// judgement about the seat: which facts go on the sheet, what each one sounds
// like, the words for "stand by", "say again" and "say your request", and
// whether to ask at all — a position with an aircraft in an emergency does
// not. A Desk records and returns a verdict; the role speaks.

const (
	// deadline bounds the reasoning call. The answer takes tens of seconds
	// when it comes at all; one that has not come in a minute is answered by
	// asking the pilot for their request, which is better than five minutes of
	// a promised answer that never arrives.
	deadline = time.Minute
	// recheck is how long an answer waits for a newer transmission to reach
	// this position before deciding it went elsewhere. Transcription and
	// judgement take seconds; this is pilot time, on the clock the deadlines
	// already run on.
	recheck = 8 * time.Second
	// maxRemembered bounds what is carried between the two activations.
	maxRemembered = 400
	// inquiryWait is how long a question waits on another position's answer.
	// A coordination crosses two consumer groups and one activation, which is
	// a second or two; a position that has not answered in twenty is not going
	// to, and the pilot gets what this seat can say without it.
	inquiryWait = 20 * time.Second
	// openWait is how long the open tier waits on a call it made: another
	// position answering through its own reasoning call, which takes tens of
	// seconds where a topic takes one.
	openWait = 45 * time.Second
)

// Question is one outstanding question: what the pilot said, which
// transmission of theirs it was, and when they were stood by about it.
type Question struct {
	Said string `json:"said"`
	// Ordinal is which of the aircraft's transmissions asked this, so the
	// answering activation can tell whether they have spoken since.
	Ordinal uint64 `json:"ordinal,omitempty"`
	// TurnID is the pilot's turn that asked, so the exchange it was asked in
	// can be told apart from the ones before it.
	TurnID  string    `json:"turnId,omitempty"`
	AskedAt time.Time `json:"askedAt"`
	// Deferred is the answer having waited once for a newer transmission
	// that has not reached this position. It waits once and no more: a
	// second firing means that transmission went to somebody else, and the
	// pilot is still owed the answer they were stood by for.
	Deferred bool `json:"deferred,omitempty"`
	// Prepared is the answer, worked out and held back one activation so that
	// a newer transmission queued while it was being worked out is heard first.
	Prepared *Reply `json:"prepared,omitempty"`
	// Inquiry is the answer waiting on another position: what was asked of it,
	// and the rest of what the pilot asked, to be said with its answer.
	Inquiry *Inquiring `json:"inquiry,omitempty"`
	// Open is the open tier's conversation, stopped on a call that has to
	// wait for another activation.
	Open *OpenState `json:"open,omitempty"`
}

// Inquiring is a question put to another position on the pilot's behalf.
type Inquiring struct {
	ID string `json:"id"`
	// Topic is what was asked.
	Topic contract.InquiryTopic `json:"topic"`
	// Station is the position asked, and Name how this seat says it.
	Station string `json:"station"`
	Name    string `json:"name,omitempty"`
	// Keys and Calls are everything else the answer named, said with the
	// reply or without it.
	Keys  []string  `json:"keys,omitempty"`
	Calls []string  `json:"calls,omitempty"`
	At    time.Time `json:"at"`
}

// Rest is the other facts and lookups the pilot asked about.
func (i *Inquiring) Rest() ([]string, []Call) {
	calls := make([]Call, 0, len(i.Calls))
	for _, recorded := range i.Calls {
		parts := strings.Split(recorded, ":")
		calls = append(calls, Call{Key: parts[0], Args: parts[1:]})
	}
	return i.Keys, calls
}

// Reply is the answer to a stood-by question, ready to say: the event that
// will record it and the words.
type Reply struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Text    string          `json:"text"`
	// Spoken is Text in the pilot's language, where the role said it in
	// another (contract.Transmission.Spoken). It is held with the answer,
	// because the answer is said an activation after it is worked out.
	Spoken   string            `json:"spoken,omitempty"`
	Language contract.Language `json:"language,omitempty"`
}

// Speaking is this reply with the words it is said in, in the pilot's
// language. English, or words that are Text, leave it as it was.
func (r *Reply) Speaking(language contract.Language, spoken string) Reply {
	out := *r
	if language.English() || spoken == "" || spoken == out.Text {
		return out
	}
	out.Spoken, out.Language = spoken, language.Or()
	return out
}

// RepliedIn makes the replies of a role with these messages. The desk keeps a
// reply for the next activation, so it holds the words twice: in English,
// which reply is given to record, and in the language the pilot will hear.
func RepliedIn(messages contract.Messages) func(contract.Input, contract.Words, func(text string) Reply) Reply {
	return func(input contract.Input, words contract.Words, reply func(text string) Reply) Reply {
		language := messages.Speaking(input.Flight.Language)
		english := reply(words.In(contract.LanguageEnglish))
		return english.Speaking(language, words.In(language))
	}
}

// Desk is one role's stand-by bookkeeping, under that role's own event and
// timer names.
type Desk struct {
	Role contract.Role
	// The role's event kinds. Unplaced is a transmission it could not place;
	// Prepared, Deferred and Retired are the outstanding question moving on,
	// and Inquired is it waiting on another position;
	// Answered, Elsewhere and Unanswered are how it ended.
	Unplaced, Prepared, Deferred, Retired string
	Inquired                              string
	// LookedUp is how a question that went to the open tier ended, said or
	// refused: the record a catalogue grows from.
	LookedUp string
	// Waiting is the open tier stopped on a call that has to wait.
	Waiting                         string
	Answered, Elsewhere, Unanswered string
	// AnswerDue is the kind of the timer that brings the question back, and
	// TimerID its ID: fixed, so a second unplaceable transmission replaces the
	// question rather than queueing behind it.
	AnswerDue, TimerID string
}

// due is this seat going to find an answer it could not give inside the turn
// that asked for it. The deadline is already past when it is set: the
// answering call reasons and takes tens of seconds where a judge takes under
// three, and one activation produces at most one transmission, so the wait is
// spent here rather than with a pilot listening to silence.
func (d *Desk) due(at time.Time) contract.TimerChange {
	return contract.TimerChange{ID: d.TimerID, Kind: d.AnswerDue, Deadline: at}
}

// Said is the transmission as a question remembers it.
func Said(input contract.Input) string {
	said := strings.TrimSpace(input.Transcript.Text)
	if len(said) > maxRemembered {
		said = said[:maxRemembered]
	}
	return said
}

// Standing is what a transmission a seat understood and cannot place gets.
type Standing int

const (
	// StandBy the pilot is stood by, and the timer returned brings the
	// question back.
	StandBy Standing = iota
	// InDoubt the words themselves are in doubt, which is "say again".
	InDoubt
	// NothingToOffer this seat holds no fact to answer from, which is "say
	// your request" on the spot.
	NothingToOffer
)

// Unplaceable records a transmission this seat understood and cannot place, and
// says what it gets. offered is how many facts the seat can report, asked only
// once the words are known to be a pilot's.
//
// A transmission that repeats itself is the transcriber looping, not a pilot
// asking. Into Toronto on 27 October Ground heard "Clearance Delivery, Ground
// Center, Arrivals, Arrivals, Arrivals, Arrivals", stood the pilot by, and
// reasoned about it for five minutes. Nobody says a word three times running,
// so a transmission that does is in doubt. And a seat with nothing to look
// through has nothing to wait for: two transmissions to say what one says is
// worse than one.
func (d *Desk) Unplaceable(rec *contract.Recorder, input contract.Input, offered func() int) (Standing, contract.TimerChange) {
	said := Said(input)
	if contract.Repeating(input.Transcript.Text) {
		d.NotStoodBy(rec, "transcript_repeats_itself")
		return InDoubt, contract.TimerChange{}
	}
	if offered() == 0 {
		d.NotStoodBy(rec, "no_facts_to_answer_from")
		return NothingToOffer, contract.TimerChange{}
	}
	rec.Add(d.Unplaced, unplaced{
		Standby: true, Said: said, Ordinal: input.Transcript.Ordinal,
		TurnID: input.Transcript.TurnID, At: input.Since(),
	})
	return StandBy, d.due(input.Since())
}

// NotStoodBy records an unplaced transmission answered on the spot, and why.
// It is for a doubt the role finds by a rule of its own.
func (d *Desk) NotStoodBy(rec *contract.Recorder, reason string) {
	rec.Add(d.Unplaced, unplaced{Standby: false, Reason: reason})
}

// Overtaken retires the outstanding question when a newer transmission has
// reached this position: that is the thing to answer now, and the older
// question is retired here rather than left for the answer timer to guess
// about.
func (d *Desk) Overtaken(rec *contract.Recorder, asked *Question, input contract.Input) {
	if asked != nil && input.Transcript != nil && input.Transcript.Ordinal > asked.Ordinal {
		rec.Add(d.Retired, retired{})
	}
}

// Step is what the answer timer firing means.
type Step int

const (
	// NothingOwed answered already, or retired with the flight. Both are
	// ordinary: the timer is cleared after its input is published, so a
	// console that died between the two fires this again.
	NothingOwed Step = iota
	// WaitOnce the pilot has spoken since, and that transmission has not
	// reached this position. Say nothing; the timer returned asks again.
	WaitOnce
	// Say the answer worked out on the last activation. Text is what to say.
	Say
	// Unreachable the aircraft is not on this frequency. The question is
	// retired and nothing is said.
	Unreachable
	// Prepare work the answer out now and record it with the Prepared kind;
	// the timer returned says it on the next activation.
	Prepare
	// NoReply the position asked on the pilot's behalf has not answered.
	// Prepare what can be said without it, from the question's Inquiry; the
	// timer returned says it on the next activation.
	NoReply
	// OpenNoReply the open tier's waiting call has not answered. Resume the
	// conversation without it, from the question's Open.
	OpenNoReply
)

// Turn is one firing of the answer timer.
type Turn struct {
	Step  Step
	Text  string
	Timer contract.TimerChange
	// Spoken and Language are Text in the pilot's language, where the reply
	// was prepared in one (Reply.Speaking).
	Spoken   string
	Language contract.Language
}

// Words is what this turn says, in the language it was prepared in.
func (t *Turn) Words() contract.Words {
	return contract.Kept(t.Text, map[contract.Language]string{t.Language: t.Spoken})
}

// Due is the second transmission coming due.
//
// The pilot may have said something since. That transmission may be the new
// thing to answer — or it may have gone to another position, or nowhere, in
// which case going silent here leaves a pilot who was told "stand by" waiting
// for an answer that never comes. A replay of a real flight did exactly that:
// stood by at FL330, spoke again on a frequency this position was not
// staffing, and heard nothing for the rest of the leg. So the answer waits
// once. A newer turn that reaches this position retires the question on
// arrival; one still here after the wait never came, and the answer the pilot
// was promised goes out.
//
// The answer itself is worked out on one activation and said on the next. The
// answering call reasons and can take minutes, and a position takes its inputs
// one at a time, so a transmission the pilot made meanwhile is queued behind
// it. Holding the answer one turn lets that transmission retire the question
// first (Delivery's D59), and the prepared answer costs no second model call.
func (d *Desk) Due(rec *contract.Recorder, asked *Question, input contract.Input) Turn {
	if asked == nil {
		return Turn{Step: NothingOwed}
	}
	if input.PilotIsAnswering(asked.Ordinal) && !asked.Deferred {
		rec.Add(d.Deferred, deferred{})
		return Turn{Step: WaitOnce, Timer: d.due(input.Since().Add(recheck))}
	}
	if prepared := asked.Prepared; prepared != nil {
		rec.Add(d.Retired, retired{})
		if !input.OnFrequency() {
			return Turn{Step: Unreachable}
		}
		rec.Add(prepared.Kind, prepared.Payload)
		return Turn{Step: Say, Text: prepared.Text, Spoken: prepared.Spoken, Language: prepared.Language}
	}
	if !input.OnFrequency() {
		rec.Add(d.Retired, retired{})
		return Turn{Step: Unreachable}
	}
	if asked.Open != nil {
		return Turn{Step: OpenNoReply, Timer: d.due(input.Since())}
	}
	if asked.Inquiry != nil {
		return Turn{Step: NoReply, Timer: d.due(input.Since())}
	}
	return Turn{Step: Prepare, Timer: d.due(input.Since())}
}

// Inquire records the question waiting on another position, and returns the
// timer that gives up on it.
func (d *Desk) Inquire(rec *contract.Recorder, input contract.Input, waiting Inquiring) contract.TimerChange {
	waiting.At = input.Since()
	rec.Add(d.Inquired, waiting)
	return d.due(input.Since().Add(inquiryWait))
}

// Replied is the answer to the question this seat is waiting on, when the
// coordination that arrived is it. An answer to a question already given up on,
// or to a different one, is not.
func (d *Desk) Replied(asked *Question, input contract.Input) (contract.InquiryAnswer, Inquiring, bool) {
	if asked == nil || asked.Inquiry == nil || asked.Prepared != nil || input.Coordination == nil {
		return contract.InquiryAnswer{}, Inquiring{}, false
	}
	answer, readable := input.Coordination.InquiryAnswer()
	if !readable || answer.ID != asked.Inquiry.ID {
		return contract.InquiryAnswer{}, Inquiring{}, false
	}
	return answer, *asked.Inquiry, true
}

// Wait records the open tier stopped on a call, and returns the timer that
// gives up on it.
func (d *Desk) Wait(rec *contract.Recorder, input contract.Input, state OpenState) contract.TimerChange {
	rec.Add(d.Waiting, state)
	return d.due(input.Since().Add(openWait))
}

// OpenReplied is the answer to the open tier's waiting call, when the
// coordination that arrived is it.
func (d *Desk) OpenReplied(asked *Question, input contract.Input) (contract.InquiryAnswer, OpenState, bool) {
	if asked == nil || asked.Open == nil || asked.Open.Pending == nil || asked.Prepared != nil || input.Coordination == nil {
		return contract.InquiryAnswer{}, OpenState{}, false
	}
	answer, readable := input.Coordination.InquiryAnswer()
	if !readable || answer.ID != asked.Open.Pending.ID {
		return contract.InquiryAnswer{}, OpenState{}, false
	}
	return answer, *asked.Open, true
}

// ReadingReplied is the aircraft answering the open tier's waiting query.
func (d *Desk) ReadingReplied(asked *Question, input contract.Input) (map[string]float64, OpenState, bool) {
	if asked == nil || asked.Open == nil || asked.Open.Pending == nil || asked.Prepared != nil || input.Reading == nil {
		return nil, OpenState{}, false
	}
	if input.Reading.ID != asked.Open.Pending.ID {
		return nil, OpenState{}, false
	}
	return input.Reading.Values, *asked.Open, true
}

// ResumeOpen carries the open tier on with the waiting call's answer.
func (d *Desk) ResumeOpen(ctx context.Context, model contract.LanguageModel, tools []Tool, state OpenState,
	result string, found bool) OpenAnswer {
	resumed, err := Resume(ctx, OpenRequest{Model: model, Role: d.Role, Tools: tools}, state, result, found)
	if err != nil {
		return OpenAnswer{Grounds: state.Grounds, Refused: err.Error()}
	}
	return resumed
}

// Resume is the timer that says a reply prepared on this activation.
func (d *Desk) Resume(input contract.Input) contract.TimerChange { return d.due(input.Since()) }

// Finding is what the pilot wanted, as far as this seat can tell.
type Finding struct {
	// Keys are the facts asked about. The role looks each value up itself.
	Keys []string
	// Calls are the lookups asked about. The role resolves each one itself.
	Calls []Call
	// Elsewhere is a request understood and not a fact this seat holds.
	Elsewhere bool
	// Reason is why there is nothing to report: which way of not knowing it
	// was, or for Elsewhere the model's own words. Recorded, never spoken.
	Reason string
	// Situation is what else was known about the flight when it was asked: the
	// context for choosing what to tell the pilot to do instead.
	Situation Situation
}

// Answered reports facts to say.
func (f *Finding) Answered() bool { return len(f.Keys) > 0 || len(f.Calls) > 0 }

// Reported is everything the answer named, facts and lookups, as recorded.
func (f *Finding) Reported() []string {
	reported := append([]string{}, f.Keys...)
	for _, call := range f.Calls {
		reported = append(reported, call.String())
	}
	return reported
}

// Find asks which of the seat's facts the stood-by question was about. Every
// way of not knowing — nothing on the sheet, a provider that failed, an answer
// that ran out of time or named no fact — is one Finding with a reason.
//
// Of the situation it reads only the exchanges before the question. They are
// what a pilot's "that", "them" and "the last two digits" point at, and with
// them the shared corpus went from 16 of 20 to 60 of 60 over three runs. The
// aircraft and its plan are left out on the same evidence: with them the model
// called "after alpha where do we go", asked at the gate, nobody's fact three
// times out of three. Those are for Explain, where gate or hold line is what
// decides the next step.
func (d *Desk) Find(ctx context.Context, model contract.LanguageModel, facts []Fact, lookups []Lookup,
	situation Situation, input contract.Input, asked Question, stateVersion uint64) Finding {

	found := d.find(ctx, model, facts, lookups, situation, input, asked, stateVersion)
	found.Situation = situation
	return found
}

func (d *Desk) find(ctx context.Context, model contract.LanguageModel, facts []Fact, lookups []Lookup,
	situation Situation, input contract.Input, asked Question, stateVersion uint64) Finding {

	if len(facts) == 0 && len(lookups) == 0 {
		return Finding{Reason: "no_facts_to_answer_from"}
	}
	// The transmission the question came in on, rebuilt: this activation is a
	// timer and has no transcript of its own.
	asking := input
	asking.Transcript = &contract.Transcript{
		Text: asked.Said, Confidence: 1, TurnID: input.EventID, Ordinal: asked.Ordinal,
	}
	bounded, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	found, err := Ask(bounded, Request{
		Model: model, Role: d.Role, Facts: facts,
		Input: asking, StateVersion: stateVersion,
		Situation: &Situation{Recent: situation.Recent},
		Lookups:   lookups,
	})
	if err != nil {
		return Finding{Reason: err.Error()}
	}
	switch {
	case found.Answered():
		return Finding{Keys: found.Keys, Calls: found.Calls}
	case found.Result == Elsewhere:
		return Finding{Elsewhere: true, Reason: found.Reason}
	default:
		return Finding{Reason: string(found.Result)}
	}
}

// Reporting is the reply that says the facts asked for, in the role's words.
func (d *Desk) Reporting(keys []string, text string) Reply {
	return reply(d.Answered, reported{Facts: keys}, text)
}

// HeldElsewhere is the reply to a request this seat holds no fact for.
func (d *Desk) HeldElsewhere(reason, text string) Reply {
	return reply(d.Elsewhere, notAnswered{Reason: reason}, text)
}

// Explained is the reply to a request this seat holds no fact for, with what
// the pilot was told to do instead.
func (d *Desk) Explained(reason, option, text string) Reply {
	return reply(d.Elsewhere, notAnswered{Reason: reason, Option: option}, text)
}

// Nobody is the explanation's option for a request no position at this console
// has anything for.
const Nobody = "nobody_has_it"

// Directed is the reply to a request this seat holds no fact for, once Explain
// has chosen: the role's own sentence for the step, or, where it has none, the
// one it says when it holds nothing. The option is recorded where the pilot was
// told of it or where nobody has it; otherwise the choice came to nothing.
func (d *Desk) Directed(replied func(contract.Input, contract.Words, func(text string) Reply) Reply, input contract.Input,
	reason, option string, step, otherwise contract.Words) Reply {

	said := otherwise
	if step != nil {
		said = contract.Addressed(input.Flight.Callsign, step)
	}
	return replied(input, said, func(text string) Reply {
		if step == nil && option != Nobody {
			return d.HeldElsewhere(reason, text)
		}
		return d.Explained(reason, option, text)
	})
}

// Explain is the question after "unable": of the options this seat offers,
// which next step fits what the pilot wanted. It returns the key, or "" for
// every way of not knowing, and the role then says the sentence it said
// before this existed.
func (d *Desk) Explain(ctx context.Context, model contract.LanguageModel, options []Option,
	situation Situation, input contract.Input, asked Question, wanted string, stateVersion uint64) string {

	if len(options) == 0 || model == nil {
		return ""
	}
	bounded, cancel := context.WithTimeout(ctx, explainDeadline)
	defer cancel()
	found, err := Explain(bounded, ExplainRequest{
		Model: model, Role: d.Role, Options: options,
		Said: asked.Said, Wanted: wanted, Situation: situation,
		ID: fmt.Sprintf("%s:%s:explain:%d", input.EventID, d.Role, stateVersion),
	})
	if err != nil {
		return ""
	}
	return found.Key
}

// LookItUp is the explanation's option for an information question this seat
// could find out with the open tier's tools. A role offers it only when the
// open tier is switched on for it, so with the switch off the explanation is
// asked exactly as it was before the open tier existed.
const LookItUp = "look_it_up"

// LookItUpOption is the option as the explanation is offered it.
func LookItUpOption() Option {
	return Option{Key: LookItUp, Detail: "the pilot asked for information this position does not hold but could " +
		"find out by looking it up in what the console knows: any airport, its runways and frequencies, procedures, " +
		"weather, fixes, airspace, traffic, the aircraft's own readings and the air around it, the flight plan. " +
		"Prefer it to an option that only sends the pilot somewhere else whenever the pilot asked for information. " +
		"Never a request to do something"}
}

// LookedUpReply is the reply for a question the open tier handled, whether its
// sentence is said or refused in favour of text the role chose.
func (d *Desk) LookedUpReply(asked Question, wanted string, open OpenAnswer, text string) Reply {
	kind := d.LookedUp
	if kind == "" {
		kind = d.Elsewhere
	}
	return reply(kind, lookedUp{Said: asked.Said, Wanted: wanted, Open: open}, text)
}

// Open is the open tier for the stood-by question, with its stable identity.
func (d *Desk) Open(ctx context.Context, model contract.LanguageModel, tools []Tool, situation Situation,
	input contract.Input, asked Question, wanted string, stateVersion uint64) OpenAnswer {
	found, err := Open(ctx, OpenRequest{
		Model: model, Role: d.Role, Tools: tools, Said: asked.Said, Wanted: wanted,
		Situation: situation, ID: fmt.Sprintf("%s:%s:open:%d", input.EventID, d.Role, stateVersion),
		Callsign: []string{input.Flight.Callsign},
	})
	if err != nil {
		return OpenAnswer{Refused: err.Error()}
	}
	return found
}

// NotKnown is the reply for every way of not knowing what was wanted.
func (d *Desk) NotKnown(reason, text string) Reply {
	return reply(d.Unanswered, notAnswered{Reason: reason}, text)
}

func reply(kind string, payload any, text string) Reply {
	body, err := json.Marshal(payload)
	if err != nil {
		body = nil
	}
	return Reply{Kind: kind, Payload: body, Text: text}
}
