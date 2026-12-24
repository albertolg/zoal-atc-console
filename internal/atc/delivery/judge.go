package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "delivery-judge-v13"
	minimumConfidence  = 0.65
	// judgeAttempts is how many times one transmission is put to the model
	// before this controller gives up and says the safe thing. Two: an answer
	// that could not be read is a provider that did not answer, and asking
	// again costs one call, while a second unreadable answer is a model that is
	// not going to produce one.
	judgeAttempts = 2
)

// intent is the meaning Delivery accepts from a pilot. The list is Delivery's
// alone: another controller hears different things and owns its own.
type intent string

const (
	// intentDistress and intentUrgency are what a pilot in trouble says.
	//
	// Two rather than one because the book distinguishes them — 7110.65BB
	// 10-1-1 b, Mayday for distress and Pan-Pan for urgency — and because only
	// distress has the right of way over all other air traffic (2-1-4 a).
	// Neither depends on the pilot using the word: 10-1-1 c says that when the
	// words are not used and you believe an emergency exists, you handle it as
	// one. Smoke in the cockpit is distress whether or not anybody said Mayday.
	intentDistress intent = "distress"
	intentUrgency  intent = "urgency"

	intentRadioCheck       intent = "radio_check"
	intentContact          intent = "contact"
	intentClearanceRequest intent = "clearance_request"
	intentVFRRequest       intent = "vfr_request"
	// intentClearanceDetail is the pilot answering something Delivery asked.
	// It exists because a clearance takes two facts the pilot supplies and they
	// rarely arrive together: without it, "charlie yankee uniform lima" on its
	// own is a transmission this controller has no way to hear.
	intentClearanceDetail intent = "clearance_detail"
	// intentDepartureRequest is the pilot asking for a departure procedure by
	// name, or for none. 4-3-2 c makes both theirs to ask: a SID is assigned
	// unless "the pilot has indicated that he/she does not wish to use a SID",
	// and the note under it expects a pilot who does not want the SID issued,
	// "or any other SID published for that location", to say so. Out of San
	// Francisco "request SFO5 departure" had no act to land on, came back
	// other_role, and the pilot was sent to Ground with an unread clearance
	// (D66).
	intentDepartureRequest intent = "departure_request"
	intentReadback         intent = "readback"
	intentSquawkReport     intent = "squawk_report"
	// intentCancel is the pilot giving a clearance back. It is theirs to give:
	// 7110.65BB 2-1-4's note records that cancelling an IFR flight plan is
	// solely the pilot's prerogative, so there is nothing here to approve or
	// refuse — only to hear, and to stop believing.
	intentCancel intent = "cancel"
	// intentUnable is the pilot refusing something that was issued. It is not a
	// readback and it is not a new request: it says the clearance in force is
	// one they cannot take, and until this existed it was "say again".
	intentUnable intent = "unable"
	// intentQuestion is the pilot asking about the clearance they hold. The
	// live transcript that started this hardening pass ended with one — "what
	// is the departure frequency and initial climb attitude?" — and got "say
	// again", because a question was not something this controller could hear.
	intentQuestion intent = "question"
	// intentOffProcedure is a pilot saying something clear that this seat has
	// no procedural act for — a remark, an observation, a question about
	// something other than their clearance, or information they are
	// volunteering.
	//
	// It exists because `unknown` was not catching them. Measured against the
	// production prompt, "sorry about that, we had the wrong headset plugged
	// in" and "we may need a few extra minutes at the gate" both came back
	// `contact`, and a question about the weather came back `other_role` — all
	// defensible readings of the descriptions below, and all of them answers
	// that are wrong in a worse way than "say again": "go ahead" invites a
	// transmission the pilot has already made, and a redirect sends them to
	// Ground, who has no more of an answer.
	//
	// So this is the act that makes the answering pass reachable, and the
	// `contact` description is narrowed alongside it. Naming what a pilot did
	// is the whole of what it does; what this controller can report about it is
	// decided afterwards, from its own facts.
	intentOffProcedure intent = "off_procedure"
	// intentAcknowledgement is a pilot saying they heard. It needs no answer,
	// which is not the same as needing "say again": one is a controller letting
	// a finished exchange finish, the other invites them to repeat it.
	intentAcknowledgement intent = "acknowledgement"
	// intentOtherRole is a request this position cannot grant. Understanding it
	// and saying who can is a different thing from not understanding it.
	intentOtherRole intent = "other_role"
	intentUnknown   intent = "unknown"
)

// JudgePromptVersion names the prompt a judgement was made under. It is
// exported so an acceptance run against a real model can record which prompt it
// passed: the answer is only evidence about the words that produced it.
func JudgePromptVersion() string { return judgePromptVersion }

func (i intent) accepted() bool { return i.priority() > 0 }

// priority is the order this controller acts in when one transmission carried
// more than one thing.
//
// It is deterministic, and it lives here rather than in the prompt, because
// which act a controller answers first is not a judgement about language. An
// aircraft in distress has the right of way over all other air traffic
// (7110.65BB 2-1-4 a). A pilot who says "cleared as filed, squawk four two
// three one — and we have smoke in the cockpit" must not be answered with
// "readback correct", and whether they are is not something to leave to
// whichever act a model happened to name first.
//
// Zero is not an intent this controller accepts at all.
func (i intent) priority() int {
	switch i {
	case intentDistress:
		return 70
	case intentUrgency:
		return 60
	case intentReadback:
		return 50
	case intentUnable:
		// With the readback, above anything that would issue something new. A
		// pilot who says they cannot take what they have is answered before a
		// controller starts giving them more.
		return 45
	case intentSquawkReport:
		return 40
	case intentCancel:
		// Below a refusal and above a request. Cancelling is the pilot deciding
		// what happens to what they hold, which comes before asking for
		// anything else in the same breath.
		return 35
	case intentClearanceRequest, intentVFRRequest, intentClearanceDetail, intentDepartureRequest:
		return 30
	case intentOtherRole:
		return 26
	case intentQuestion:
		// Information, which is where the order puts it: after anything that
		// changes what an aircraft holds, before anything that changes nothing.
		return 25
	case intentRadioCheck:
		return 20
	case intentAcknowledgement:
		return 15
	case intentOffProcedure:
		// Above contact and below everything that is a request or an answer.
		// A pilot who opens with their callsign and then says something else
		// has said something else, and answering "go ahead" to it is the
		// failure this act was added for.
		return 12
	case intentContact:
		// Weakest on purpose. Contact is by definition an opening call that
		// asks for nothing yet, so if the same breath carried anything else,
		// the call was not asking for nothing.
		return 10
	case intentUnknown:
		return 1
	default:
		return 0
	}
}

// urgent reports whether this is somebody in trouble.
func (i intent) urgent() bool { return i == intentDistress || i == intentUrgency }

// changesTheClearance reports whether acting on this would alter what the
// aircraft holds.
func (i intent) changesTheClearance() bool {
	switch i {
	case intentClearanceRequest, intentVFRRequest, intentClearanceDetail, intentDepartureRequest:
		return true
	default:
		return false
	}
}

// judgement is the model's reading of one transmission, in Delivery's intents.
// Every slot is resolved against the dataset or against what Delivery itself
// already said before it reaches a radio.
type judgement = contract.Act[intent]

// maxActs bounds how many things one transmission is allowed to be.
//
// A pilot saying four separate things in one breath on a delivery frequency is
// a transcription that has run together, not four acts; taking the first three
// is better than either refusing the turn or letting a long one become a list.
const maxActs = 3

// hearing is everything one transmission turned out to be, in the order this
// controller will deal with them (contract.Heard).
//
//	cleared as filed, squawk four two three one; what was the departure frequency?
//	mayday, smoke in the cockpit, shutting down at the gate
//
// The acts behind the first leave "slots" out when there is nothing to put in
// it, which is not a style preference. Asked to write an empty object inside
// that list the model produced `"slots:{}` — a key missing its closing quote —
// often enough to lose whole transmissions. A console does not repair broken
// model output, it refuses it, so the fix is to stop asking for the token that
// comes out broken.
type hearing struct {
	contract.Heard[intent]
	// ambiguous records that the pilot asked for two things this controller
	// cannot do both of, so nothing was acted on. It is a reason, not an error.
	ambiguous string
}

// primary is the act to answer.
func (h *hearing) primary() judgement { return h.Primary(intentUnknown) }

// everything is every act heard, for a record that has to say what was refused
// rather than only that something was.
func (h *hearing) everything() []string {
	return append([]string{string(h.primary().Intent)}, h.Also()...)
}

// answerable reports whether an act can be answered on its own terms, which is
// what promoting it out of the list means.
//
// Two cannot. A readback and a squawk report are checked against the code that
// was issued, and one promoted without a code to check would be answered
// "negative" for having been read back correctly — a correction the pilot did
// nothing to earn. The prompt asks for slots on a secondary act only where
// there is something to put in them, so this is the ordinary case rather than a
// failure, and leaving such an act where the model put it costs nothing: it is
// still recorded, and the act that outranks it is still answered.
func answerable(act judgement) bool {
	switch act.Intent {
	case intentReadback, intentSquawkReport:
		return strings.TrimSpace(act.Slots["squawk"]) != ""
	default:
		return true
	}
}

// incompatible reports two acts this controller must not choose between.
//
// Narrow on purpose. Most pairs are fine and merely ordered: a question behind
// a readback is answered later, a level behind a request refines it. What is
// not fine is being asked for an IFR clearance and a VFR departure in the same
// breath, because acting on either one is picking which rules this flight is
// leaving under — and that is the pilot's to say, not a controller's to infer
// and not a model's to rank.
func (h *hearing) incompatible() bool {
	kinds := map[intent]bool{h.Act.Intent: h.Act.Intent.changesTheClearance()}
	for _, other := range h.Others {
		if other.Intent.changesTheClearance() {
			kinds[other.Intent] = true
		}
	}
	return kinds[intentClearanceRequest] && kinds[intentVFRRequest]
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"delivery_state"`
	Flight       contract.FlightView  `json:"flight"`
	Station      contract.StationView `json:"station"`
	Transcript   contract.Transcript  `json:"transcript"`
}

func (m *Module) judge(ctx context.Context, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	// A call made by pressing one of this position's buttons is already
	// understood: the key names the act. One it no longer offers is judged by
	// its words, as a typed turn is.
	if heard, ok := m.pressed(ctx, state, input); ok {
		return heard, nil
	}
	if m.model == nil {
		return hearing{}, fmt.Errorf("delivery: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("delivery: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("delivery: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside an airport Clearance Delivery
controller. Classify the pilot's meaning and extract the values they said. You do not issue,
approve, amend or invent any clearance, route, altitude, departure frequency or transponder
code. Never fill a slot with a value the pilot did not say.

Return exactly one JSON object with this schema:
{"intent":"...","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

Most transmissions are one act, and then omit "also" entirely. When the pilot clearly did
two separate things in one breath, put the one you would answer first in the top-level
fields and name the rest in "also", at most two. Entries in "also" carry an intent and a
confidence, and slots only when the pilot actually said a value for one — leave the "slots"
key out entirely when there is nothing to put in it. Do not split one act into two, and
never invent an act to fill "also".

Intents:
- distress: the pilot is in grave and imminent danger. "Mayday" says so outright, and so
  do fire, smoke, an engine failure or a total systems failure without the word.
- urgency: the pilot has a problem that is not yet grave. "Pan-Pan" says so outright, and
  so do minimum fuel, a sick passenger, or an equipment failure they can manage.
- radio_check: the pilot asks for a radio or readability check.
- contact: an opening call that reports only who they are and where they are, and says nothing
  else at all. A transmission that also asks something, reports something or remarks on
  something is not contact, however it begins.
- clearance_request: the pilot asks for an IFR clearance to somewhere. "Ready to copy" is the
  request: an opening call that says IFR (or "IFR service") to a destination and "ready to copy"
  is asking for the clearance, never contact, however garbled the identifier is.
- vfr_request: the pilot asks to depart VFR, or asks for a squawk without an IFR clearance.
  Slot "vfr": "local", "departing" or "special", when they say which.
- clearance_detail: the pilot supplies a destination or a cruise altitude on its own, with no
  request wrapped around it. This is what answering the controller's question sounds like:
  the identifier alone, or the level alone.
- departure_request: the pilot asks for a particular departure procedure (SID) by name, or asks
  to depart without one ("no SID"), whether or not they already hold a clearance.
- cancel: the pilot gives back a clearance they hold, or cancels IFR.
- unable: the pilot says they cannot accept something that was issued to them.
- readback: the pilot repeats a clearance they were just given.
- squawk_report: the pilot reports the code they are squawking, without repeating a clearance.
- question: the pilot asks about a clearance they have already been given — what the departure
  frequency was, what altitude, what the code was, where they are cleared to.
- acknowledgement: the pilot says they heard and wants nothing. "Roger", "wilco", "thanks".
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than their clearance, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply no
  procedural act for them. Prefer this over unknown whenever you can tell what they said.
- other_role: an understandable request this position cannot grant because granting it
  belongs to another controller — taxi, pushback, engine start, a runway. A departure
  procedure is never other_role: it is departure_request. Asking about
  conditions is not a request to grant and is off_procedure.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "destination_icao": the destination airport identifier, when they said or spelled one,
  as four letters: "CYYZ". Phonetic spelling counts: "charlie yankee yankee zulu" is CYYZ.
  A departure procedure is named after the field the aircraft is leaving and contains an
  identifier that is never the destination: in "CYOW4 departure", "the CYOW four departure"
  or "TICAT1", the procedure is not a place they are going. Leave the slot empty rather
  than fill it from one.
- "destination": the destination as they said it when they gave no identifier: "Toronto".
- "altitude_ft": the cruise altitude they requested, in feet, digits only. "flight level
  two three zero" is "23000", "eight thousand" is "8000".
- "squawk": the four-digit transponder code named in a readback or a squawk report: "4231".
- "problem": what is wrong, in the pilot's own words, on a distress or urgency act:
  "smoke in the cockpit", "minimum fuel", "sick passenger".
- "element": on a question or an unable, which part of the clearance they meant, exactly one
  of "departure_frequency", "altitude", "squawk", "destination", "departure" (the departure
  procedure). Omit it when they meant the whole clearance or it is not clear which part.
- "departure": on departure_request, or on clearance_request when they ask for one, the
  departure procedure they want, as its identifier: letters then the number in digits.
  "the SFO five departure" is "SFO5", "sahey four" is "SAHEY4". "none" when they ask for
  no SID.
- "transition": the transition of that departure, when they name one: "KAYEX".
- "callsign": the callsign the pilot used for themselves, as they said it: "AC21",
  "Air Canada twenty one", "november one two three". Omit it when they did not say one.
  You are reporting what they called themselves, never deciding which aircraft they are.
- "information": the ATIS information letter the pilot says they have, as the single letter:
  "with information Bravo" is "B", "we have information x-ray" is "X", "information alpha"
  is "A". It is reported information and never a destination or a callsign, and a pilot who
  did not mention one leaves the slot out.
Use {} when the pilot said none of them. Confidence must be between 0 and 1, per act.

These words were transcribed by a machine, not typed by the pilot. It writes numbers as
digits at least as often as words and mangles words that sound like other words, and none
of that changes what was said: "squawk four two three one", "squawk 4231" and "squat 4231"
all fill "squawk" with "4231", and "flight level two three zero" and "FL230" are both
"23000". Fill the slot from the digits exactly as readily as from the words.

Examples. Deliberately few: the configured model degenerates into a run of pad tokens
once this prompt passes a certain length, and the first thing it stopped answering was a
mayday. Every example here earns its place by a case in the acceptance corpus that fails
without it — six were removed for costing more than they bought.

Examples:
Pilot: "delivery, how do you read?" -> {"intent":"radio_check","confidence":0.94,"slots":{}}
Pilot: "delivery, AC21, IFR to charlie yankee yankee zulu, flight level two niner zero" -> {"intent":"clearance_request","confidence":0.95,"slots":{"callsign":"AC21","destination_icao":"CYYZ","altitude_ft":"29000"}}
Pilot: "ottawa delivery, november one two three, gate twelve, information alpha" -> {"intent":"contact","confidence":0.9,"slots":{}}
Pilot: "delivery, november one two three, IFR to charlie yankee yankee zulu, requesting flight level two three zero" -> {"intent":"clearance_request","confidence":0.95,"slots":{"destination_icao":"CYYZ","altitude_ft":"23000"}}
Pilot: "november one two three, VFR to the north, request squawk" -> {"intent":"vfr_request","confidence":0.92,"slots":{}}
Pilot: "charlie yankee uniform lima" -> {"intent":"clearance_detail","confidence":0.9,"slots":{"destination_icao":"CYUL"}}
Pilot: "flight level two three zero" -> {"intent":"clearance_detail","confidence":0.9,"slots":{"altitude_ft":"23000"}}
Pilot: "cleared to charlie yankee yankee zulu as filed, flight level two three zero, squawk four two three one, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"callsign":"november one two three","destination_icao":"CYYZ","altitude_ft":"23000","squawk":"4231"}}
Pilot: "Clear to CYHM as filed. Climb and maintain FL230. Departure frequency 128.175. Squawk 4231." -> {"intent":"readback","confidence":0.94,"slots":{"destination_icao":"CYHM","altitude_ft":"23000","squawk":"4231"}}
Pilot: "squawking four two three one" -> {"intent":"squawk_report","confidence":0.94,"slots":{"squawk":"4231"}}
Pilot: "cancel IFR, november one two three" -> {"intent":"cancel","confidence":0.96,"slots":{"callsign":"november one two three"}}
Pilot: "request SFO5 departure" -> {"intent":"departure_request","confidence":0.94,"slots":{"departure":"SFO5"}}
Pilot: "november one two three, we'd like to go no SID" -> {"intent":"departure_request","confidence":0.92,"slots":{"departure":"none"}}
Pilot: "unable flight level two three zero" -> {"intent":"unable","confidence":0.94,"slots":{"element":"altitude"}}
Pilot: "what was the departure frequency again" -> {"intent":"question","confidence":0.93,"slots":{"element":"departure_frequency"}}
Pilot: "toronto delivery, good afternoon, AC21 with IFR service to CYUL, ready to copy" -> {"intent":"clearance_request","confidence":0.95,"slots":{"destination_icao":"CYUL"}}
Pilot: "delivery, november one two three, IFR to CYYZ, with information bravo" -> {"intent":"clearance_request","confidence":0.95,"slots":{"destination_icao":"CYYZ","information":"B"}}
Pilot: "roger, thanks" -> {"intent":"acknowledgement","confidence":0.95,"slots":{}}
Pilot: "delivery, november one two three, sorry about that, we had the wrong headset in" -> {"intent":"off_procedure","confidence":0.92,"slots":{}}
Pilot: "november one two three, just so you know we may need a few extra minutes at the gate" -> {"intent":"off_procedure","confidence":0.9,"slots":{}}
Pilot: "delivery, november one two three, request taxi" -> {"intent":"other_role","confidence":0.93,"slots":{}}
Pilot: "good morning" -> {"intent":"unknown","confidence":0.97,"slots":{}}
Pilot: "mayday mayday mayday, november one two three, smoke in the cockpit" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"smoke in the cockpit"}}
Pilot: "pan pan, november one two three, sick passenger on board" -> {"intent":"urgency","confidence":0.96,"slots":{"problem":"sick passenger"}}
Pilot: "cleared as filed, squawk four two three one, november one two three, and we are shutting down, we have smoke" -> {"intent":"readback","confidence":0.94,"slots":{"squawk":"4231"},"also":[{"intent":"distress","confidence":0.93,"slots":{"problem":"smoke"}}]}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken)

	// Asked twice at most, and only when the answer could not be read.
	//
	// A provider that returns no JSON object at all has not judged anything —
	// it has failed to answer, the way a dropped connection fails to answer —
	// and the safe outcome for that is "say again". Which is correct, and is
	// also what a pilot declaring an emergency gets, because "say again" is
	// what every unreadable turn becomes. The configured model does this on
	// roughly one call in seventy, which is rare enough to look like nothing
	// and often enough to land on a mayday.
	//
	// So an unreadable answer is asked again once, under an ID of its own so
	// the shared completion cache does not hand back the same unreadable text.
	// A provider error is not retried: that is a timeout or an outage, and
	// internal/llm already bounds those.
	return contract.InvokeReadable(ctx, m.model, contract.ModelRequest{
		ID:   input.EventID + ":delivery:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleDelivery, Task: contract.ModelTaskJudge,
		PromptVersion: judgePromptVersion, Prompt: prompt,
		Transcript: input.Transcript.Text,
	}, judgeAttempts, parseJudgement)
}

// parseJudgement reads the first object in what the model wrote.
//
// The prompt asks for exactly one object and most of the time that is what
// arrives, sometimes inside a fence. But a model that has been asked to reason
// about a hard case will occasionally think out loud — prose, a candidate
// answer, a correction, a second candidate — and everything from the first
// brace to the last one is then a span of several objects and English, which
// parses as nothing. Nothing here repairs anything: an object that is not
// valid JSON still fails, which is what it should do.
func parseJudgement(text string) (hearing, error) {
	objects := contract.JSONObjects(text)
	if len(objects) == 0 {
		return hearing{}, fmt.Errorf("delivery: model judgement is not a JSON object")
	}
	read, err := contract.ReadActs(objects[0], actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("delivery: %w", err)
	}
	heard := hearing{Heard: read}
	if heard.incompatible() && !heard.primary().Intent.urgent() {
		// Two things this controller must not choose between. Somebody in
		// trouble is still answered first: an emergency does not become
		// ambiguous because the same breath also asked for a clearance.
		heard.ambiguous = "delivery_incompatible_requests"
	}
	return heard, nil
}

// actRules is how Delivery reads a judgement. A broken one is refused whole,
// and an act it cannot answer on its own terms is never put first.
var actRules = contract.ActRules[intent]{
	Accepted: intent.accepted, Priority: intent.priority, Unknown: intentUnknown,
	MinimumConfidence: minimumConfidence, MaxActs: maxActs, Answerable: answerable,
}
