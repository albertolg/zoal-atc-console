package ground

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "ground-judge-v23"
	minimumConfidence  = 0.65
	// A syntactically unreadable completion is a provider that did not answer,
	// so Ground asks once more under a distinct request ID. Provider errors are
	// not retried here; transport and outage policy belongs to the adapter.
	judgeAttempts = 2
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

// intent is the meaning Ground accepts from a pilot. The list is Ground's
// alone: another controller hears different things and owns its own.
type intent string

const (
	// Distress and urgency are separate because FAA JO 7110.65BB 10-1-1
	// distinguishes Mayday from Pan-Pan, and only distress receives the
	// right-of-way priority in 2-1-4. The words themselves are not required:
	// smoke or fire is still distress when the pilot omits "Mayday."
	intentDistress intent = "distress"
	intentUrgency  intent = "urgency"

	intentRadioCheck  intent = "radio_check"
	intentContact     intent = "contact"
	intentTaxiRequest intent = "taxi_request"
	intentPushback    intent = "pushback_request"
	// intentClearanceRequest is a pilot asking Ground for the IFR clearance
	// or VFR departure clearance that Clearance Delivery issues. At CYYZ
	// DAL114 asked four times — "Pearson ground, Delta 114 at spot 142,
	// looking to pick up IFR to Los Angeles" — and was told "go ahead" twice
	// and "Ground has no information on that" twice, because the request was
	// on no list here.
	intentClearanceRequest intent = "clearance_request"
	intentTaxiDetail       intent = "taxi_detail"
	intentCrossingRequest  intent = "crossing_request"
	intentProgressive      intent = "progressive_request"
	// intentOffRoute is a pilot saying they are not on the route they were
	// given, which is answered with one from where they are.
	intentOffRoute        intent = "off_route_report"
	intentReadback        intent = "readback"
	intentHoldShortReport intent = "hold_short_report"
	intentUnable          intent = "unable"
	intentQuestion        intent = "question"
	intentAcknowledgement intent = "acknowledgement"
	// intentOffProcedure is a pilot saying something clear that this seat has
	// no procedural act for — a remark, an observation, a question about
	// something other than the instruction they hold, or information they are
	// volunteering. It is D49's act, and it exists because `unknown` catches
	// almost none of this: measured at Delivery, an apology came back as an
	// opening call and got "go ahead", and a question about conditions was
	// redirected to another position that had no more of an answer.
	intentOffProcedure intent = "off_procedure"
	intentUnknown      intent = "unknown"
)

func (i intent) accepted() bool {
	return i.priority() > 0
}

// priority is the order Ground works the acts in one transmission. It is a
// controller rule, not a language judgement, so the model never gets to bury a
// Mayday behind the readback or taxi request it happened to list first.
func (i intent) priority() int {
	switch i {
	case intentDistress:
		return 90
	case intentUrgency:
		return 80
	case intentReadback:
		return 70
	case intentUnable:
		return 68
	case intentHoldShortReport:
		return 65
	case intentCrossingRequest:
		return 60
	case intentTaxiRequest:
		return 50
	// A pushback is answered just under a taxi request. They are the same
	// moment in the same conversation, and a pilot who asks for both in one
	// breath is told about the taxi they can have before the push they cannot.
	case intentPushback:
		return 48
	case intentTaxiDetail:
		return 49
	case intentClearanceRequest:
		return 47
	case intentProgressive:
		return 45
	// Above a taxi request: "we missed our turn, request new taxi" is one thing,
	// and this is the act that knows where they are.
	case intentOffRoute:
		return 52
	case intentQuestion:
		return 40
	case intentRadioCheck:
		return 20
	case intentAcknowledgement:
		return 15
	case intentOffProcedure:
		// Above contact and below every act that asks or answers. A pilot who
		// opens with their callsign and then says something else has said
		// something else, and "go ahead" is not an answer to it.
		return 12
	case intentContact:
		return 10
	case intentUnknown:
		return 1
	default:
		return 0
	}
}

// judgement is one act heard, in this seat's intents.
type judgement = contract.Act[intent]

// maxActs bounds a compound transmission. More than three acts is treated as
// a failed judgement, not truncated into an arbitrary instruction.
const maxActs = 3

// hearing is everything one transmission turned out to be, in the order this
// position will deal with them (contract.Heard).
type hearing struct {
	contract.Heard[intent]
}

func (h *hearing) primary() judgement { return h.Primary(intentUnknown) }

func (h *hearing) deferred() []DeferredAct {
	if len(h.Others) == 0 {
		return nil
	}
	deferred := make([]DeferredAct, 0, len(h.Others))
	for _, act := range h.Others {
		slots := make(map[string]string, len(act.Slots))
		maps.Copy(slots, act.Slots)
		deferred = append(deferred, DeferredAct{Intent: string(act.Intent), Slots: slots})
	}
	return deferred
}

// slot returns the first of several slot names the model may have filled.
// Which slot a value landed in is a detail of how the transmission was worded;
// what Ground needs is the value.
func slot(j judgement, names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(j.Slots[name]); value != "" {
			switch name {
			case "runway", "hold_short":
				return normalizeRunwaySlot(value)
			case "destination", "origin":
				if looksLikeRunwaySlot(value) {
					return normalizeRunwaySlot(value)
				}
				return normalizeSurfaceNumbers(value)
			default:
				return value
			}
		}
	}
	return ""
}

var surfaceDigits = map[string]string{
	"zero": "0", "oh": "0",
	"one": "1", "wun": "1",
	"two":   "2",
	"three": "3", "tree": "3",
	"four": "4", "fower": "4",
	"five": "5", "fife": "5",
	"six":   "6",
	"seven": "7",
	"eight": "8", "ait": "8",
	"nine": "9", "niner": "9",
}

var surfaceCardinals = map[string]string{
	"ten": "10", "eleven": "11", "twelve": "12", "thirteen": "13",
	"fourteen": "14", "fifteen": "15", "sixteen": "16",
	"seventeen": "17", "eighteen": "18", "nineteen": "19",
}

var surfaceTens = map[string]int{
	"twenty": 20, "thirty": 30, "forty": 40, "fifty": 50,
	"sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

// normalizeSurfaceNumbers converts only unambiguous number words in a model
// slot. The value remains grounded in what the model extracted; this merely
// gives chart data written as "07" or "Gate 12" the same representation as
// radio words "zero seven" and "Gate twelve".
func normalizeSurfaceNumbers(value string) string {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(value)))
	if len(words) == 0 {
		return ""
	}

	normalized := make([]string, 0, len(words))
	for i := 0; i < len(words); i++ {
		word := strings.Trim(words[i], ",.")
		if value, found := surfaceDigits[word]; found {
			normalized = append(normalized, value)
			continue
		}
		if value, found := surfaceCardinals[word]; found {
			normalized = append(normalized, value)
			continue
		}
		if value, found := surfaceTens[word]; found {
			if i+1 < len(words) {
				if unit, ok := surfaceDigits[strings.Trim(words[i+1], ",.")]; ok && unit != "0" {
					normalized = append(normalized, fmt.Sprint(value+int(unit[0]-'0')))
					i++
					continue
				}
			}
			normalized = append(normalized, fmt.Sprint(value))
			continue
		}
		normalized = append(normalized, word)
	}
	return strings.Join(normalized, " ")
}

// looksLikeRunwaySlot distinguishes a bare runway designator ("zero seven")
// from a named place whose number is not a runway ("Gate twelve").
func looksLikeRunwaySlot(value string) bool {
	words := strings.Fields(strings.NewReplacer("-", " ", ",", " ", ".", " ").Replace(strings.ToLower(value)))
	if len(words) == 0 {
		return false
	}
	for _, word := range words {
		if runwaySlotWord(word) {
			continue
		}
		return false
	}
	return true
}

func runwaySlotWord(word string) bool {
	switch word {
	case "runway", "rwy", "rw", "left", "right", "center", "centre":
		return true
	}
	if surfaceDigits[word] != "" || surfaceCardinals[word] != "" || surfaceTens[word] != 0 {
		return true
	}
	for _, char := range strings.ToUpper(word) {
		if (char < '0' || char > '9') && char != 'L' && char != 'R' && char != 'C' {
			return false
		}
	}
	return word != ""
}

// normalizeRunwaySlot accepts only a complete runway designation. An uncertain
// value must become empty rather than allowing the contract normalizer to pick
// the one digit it happened to understand from the rest of the words.
func normalizeRunwaySlot(value string) string {
	if !looksLikeRunwaySlot(value) {
		return ""
	}
	normalized := contract.NormalizeRunway(normalizeSurfaceNumbers(
		strings.NewReplacer("-", " ", ",", " ", ".", " ").Replace(value)))
	if len(normalized) < 2 || len(normalized) > 3 {
		return ""
	}
	number, err := strconv.Atoi(normalized[:2])
	if err != nil || number < 1 || number > 36 {
		return ""
	}
	if len(normalized) == 3 && !strings.ContainsRune("LRC", rune(normalized[2])) {
		return ""
	}
	return normalized
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        judgeStateContext    `json:"ground_state"`
	Flight       judgeFlightContext   `json:"flight"`
	Station      contract.StationView `json:"station"`
	World        contract.WorldView   `json:"world"`
	Transcript   contract.Transcript  `json:"transcript"`
}

// judgeStateContext carries only conversational posture. Exact instructions,
// routes, runway values, callsigns and transaction IDs are intentionally
// absent: showing the model an expected readback lets it repair missing or
// damaged pilot words toward Ground's own answer before policy can compare
// them.
type judgeStateContext struct {
	ContactEstablished   bool   `json:"contact_established,omitempty"`
	LastIntent           string `json:"last_intent,omitempty"`
	Emergency            bool   `json:"emergency,omitempty"`
	TaxiIssued           bool   `json:"taxi_issued,omitempty"`
	TaxiAwaitingReadback bool   `json:"taxi_awaiting_readback,omitempty"`
	TaxiInbound          bool   `json:"taxi_inbound,omitempty"`
	// AwayAtTower says this aircraft has been handed to Tower to cross a
	// runway and has not been given back. A pilot asking about the crossing
	// while it is true is asking the wrong position.
	AwayAtTower           bool `json:"away_at_tower,omitempty"`
	Progressive           bool `json:"progressive,omitempty"`
	HandedToTower         bool `json:"handed_to_tower,omitempty"`
	TaxiRequestPending    bool `json:"taxi_request_pending,omitempty"`
	TaxiDestinationNeeded bool `json:"taxi_destination_needed,omitempty"`
	TaxiPositionNeeded    bool `json:"taxi_position_needed,omitempty"`
	// HoldPositionIssued says Ground's last instruction was "hold position",
	// for traffic ahead or on the route. Without it "Hope position Air
	// Canada 21." — the transcriber's "hold position" — was judged
	// off_procedure at Hanoi and stood by (G67).
	HoldPositionIssued bool `json:"hold_position_issued,omitempty"`
}

func languageState(state State, at time.Time) judgeStateContext {
	view := judgeStateContext{
		ContactEstablished: state.ContactEstablished,
		LastIntent:         state.LastIntent,
		Emergency:          state.Emergency,
		Progressive:        state.Progressive,
		HandedToTower:      state.HandedToTower,
	}
	if state.Taxi != nil {
		view.TaxiIssued = true
		view.TaxiAwaitingReadback = !state.Taxi.ReadBack
		view.TaxiInbound = state.Taxi.Inbound
	}
	if state.AwayAtTower != "" {
		view.AwayAtTower = true
	}
	if state.SpacingHeld != "" || state.heldForTraffic() {
		view.HoldPositionIssued = true
	}
	if request := state.openTaxiConversation(at); request != nil && request.Requested {
		view.TaxiRequestPending = true
		view.TaxiDestinationNeeded = request.Needed == "destination"
		view.TaxiPositionNeeded = request.Needed == "position"
	}
	return view
}

// judgeFlightContext deliberately excludes identity. The model extracts the
// name the pilot said; showing it the simulator's expected callsign would let
// it repair a damaged or different name toward the answer before deterministic
// policy got the chance to compare the two.
type judgeFlightContext struct {
	Phase string `json:"phase,omitempty"`
}

func (m *Module) judge(ctx context.Context, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	// "Say again" for words the pilot never heard asks for them, and is
	// decided again (taxiAgain).
	if again, unheard := taxiAgain(state, input); unheard {
		return hearing{Act: again}, nil
	}
	// A call made by pressing one of this position's buttons is already
	// understood: the key names the act. One it no longer offers is judged by
	// its words, as a typed turn is.
	if heard, ok := m.pressed(ctx, state, input); ok {
		return heard, nil
	}
	if m.model == nil {
		return hearing{}, fmt.Errorf("ground: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: languageState(state, input.Since()),
		Flight:  judgeFlightContext{Phase: input.Flight.Phase},
		Station: input.Station, World: judgeWorld(input.World), Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("ground: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("ground: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside an airport Ground controller.
Classify the pilot's meaning and extract the values they said. You do not issue, approve,
or invent any ATC clearance, taxi route, runway crossing or instruction. Never fill a slot
with a value the pilot did not say.

Return exactly one JSON object with this schema:
{"intent":"...","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

Most transmissions are one act, and then omit "also" entirely. When the pilot clearly did
two separate things in one breath, put one in the top-level fields and name the rest in
"also", at most two. Entries in "also" carry an intent and confidence, and slots only when
the pilot actually said a value for one. Do not split one act into two, and never invent an
act to fill "also". A callsign attached to another act is not a separate contact, and an act
that inherently responds to Ground is not also an acknowledgement. Add an acknowledgement
only for separate acknowledgement words, and add contact only for a separate opening report
that would stand as its own act. A report that the aircraft is holding short is one
hold_short_report, not also a readback merely because controller facts say a readback is
pending. Ground applies operational priority after you return the grounded acts.

Intents:
- distress: the pilot is in grave and imminent danger. "Mayday" says so outright, and so
  do fire, smoke, collision, evacuation, or a total failure without the word.
- urgency: the pilot has a problem that is not yet grave. "Pan-Pan" says so outright, and
  so do minimum fuel, a sick passenger, or a manageable equipment failure.
- radio_check: the pilot asks for a radio or readability check.
- contact: an opening call that reports only who they are and where they are, and says
  nothing else at all. A transmission that also asks something, reports something or remarks
  on something is not contact, however it begins.
  An ATIS code such as "information Bravo" is reported information, never a destination.
- taxi_request: the pilot asks to taxi or be moved on the surface, whether departing to
  a runway or arriving at a stand. An arrival that says it is off or clear of a runway and
  names where it is going is asking, however few words it uses.
- pushback_request: the pilot asks specifically to push back, or to be pushed off a stand
  or gate. Only when they say push; a plain request to taxi is taxi_request.
- clearance_request: the pilot asks for their IFR clearance or a VFR departure clearance —
  "ready to copy", "request IFR to Los Angeles", "looking to pick up our clearance". That is
  Clearance Delivery's to issue, not Ground's, but recognise it here whoever they called.
- taxi_detail: a bare destination or position supplied in direct answer to Ground's open
  taxi question. Use this only when the controller facts say a taxi request is pending.
- crossing_request: the pilot asks to cross a specific runway.
- progressive_request: the pilot asks for progressive taxi or says they are unfamiliar or lost.
- off_route_report: the pilot says they are not where their taxi route goes: they missed or
  overshot a turn, turned the wrong way, or are on the wrong taxiway. This is not
  progressive_request, which asks for step-by-step help without saying they went wrong.
- readback: the pilot repeats instructions they were just given. When the controller facts
  say hold_position_issued, a transmission repeating "hold position" with their callsign is
  a readback even when the transcriber damaged the words ("hope position", "old position").
- hold_short_report: the pilot reports they are holding short of a runway, or ready for
  departure at it — "holding short runway one four", "ready for departure runway zero five".
- unable: the pilot says they cannot comply with, accept, or follow an instruction.
- question: the pilot asks Ground to repeat its latest instruction or asks what route,
  destination, hold-short runway, or crossing Ground issued.
- acknowledgement: the pilot only acknowledges or closes the exchange, such as "roger",
  "wilco", "thanks", or "stand by". It is not a readback. A pilot already taxiing who
  repeats "continue taxi" is acknowledging it, not asking to taxi.
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than the instruction they hold, or
  information they are volunteering about the flight. The words arrived perfectly well and
  there is simply no procedural act for them. Prefer this over unknown whenever you can tell
  what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "destination": where they want to go, or the assigned departure runway they repeat in a
  taxi readback, as said: "runway 07", "gate 12", "the north ramp". An
  intersection they ask to depart from is kept with it: "runway 15L at kilo",
  or "intersection kilo" when they name no runway.
- "origin": where they say they are now.
- "runway": the runway named in a crossing request, crossing-clearance readback, or
  hold-short report.
- "route": taxiways repeated in a taxi readback, in order, space separated: "alpha bravo".
- "hold_short": the runway named in a readback's hold-short element.
- "problem": what is wrong, in the pilot's own words, on a distress or urgency act.
- "element": the part named in a question or inability. Use only "route", "destination",
  "hold_short", or "crossing". Omit it for a request to repeat the whole instruction or
  when the pilot did not identify a part.
- "callsign": the callsign the pilot used for themselves, as said: "Test 123",
  "test one two three", "November one two three". "Tree", "fife" and "niner" are how
  three, five and nine are said: "test one two tree" is "test 123". Omit it when they said
  none. You are reporting what they called themselves, never deciding which aircraft they are.
For charted surface identifiers, write spoken number words as digits: "zero seven" is
"07", "one four left" is "14L", and "gate twelve" is "gate 12". This is formatting
only: never repair an uncertain word or choose a value from the airport facts. Never infer
a missing readback value from Current controller facts, even when only one instruction is
outstanding. If the pilot says a slot label but its value is absent, omit that slot.
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "how do you hear me down there?" -> {"intent":"radio_check","confidence":0.93,"slots":{}}
Pilot: "continue to taxi, new zealand 1551" -> {"intent":"acknowledgement","confidence":0.93,"slots":{"callsign":"new zealand 1551"}}
Pilot: "ground, test one two three, gate twelve, information bravo" -> {"intent":"contact","confidence":0.95,"slots":{"callsign":"test 123","origin":"gate 12"}}
(Contact is only ever who and where. The same opening followed by a remark, an observation or
anything else the pilot chose to say is off_procedure, not contact.)
Pilot: "pearson ground, delta one one four at spot one four two, looking to pick up IFR to los angeles, we have information bravo" -> {"intent":"clearance_request","confidence":0.94,"slots":{"callsign":"delta 114","origin":"spot 142"}}
Pilot: "ground, november one two three, gate twelve, ready to taxi runway zero seven" -> {"intent":"taxi_request","confidence":0.95,"slots":{"callsign":"november 123","origin":"gate 12","destination":"runway 07"}}
Pilot, after Ground asks for position: "gate twelve" -> {"intent":"taxi_detail","confidence":0.94,"slots":{"origin":"gate 12"}}
Pilot, after Ground asks for destination: "runway zero seven" -> {"intent":"taxi_detail","confidence":0.94,"slots":{"destination":"runway 07"}}
Pilot: "ground, november one two three, request runway one five left at kilo" -> {"intent":"taxi_request","confidence":0.94,"slots":{"callsign":"november 123","destination":"runway 15L at kilo"}}
Pilot: "november one two three, could we take intersection charlie five" -> {"intent":"taxi_request","confidence":0.9,"slots":{"callsign":"november 123","destination":"intersection charlie 5"}}
Pilot: "we're off at charlie, taxi to the gate" -> {"intent":"taxi_request","confidence":0.9,"slots":{"origin":"charlie","destination":"gate"}}
Pilot, after Ground asks for the gate: "gate five two" -> {"intent":"taxi_detail","confidence":0.94,"slots":{"destination":"gate 52"}}
Pilot, after Ground asks for the gate: "we don't have a gate assigned" -> {"intent":"taxi_detail","confidence":0.92,"slots":{"destination":"gate"}}
Pilot, after Ground asks for the gate: "any gate is fine" -> {"intent":"taxi_detail","confidence":0.92,"slots":{"destination":"gate"}}
Pilot, after Ground asks for the gate: "please assign us a gate" -> {"intent":"taxi_detail","confidence":0.92,"slots":{"destination":"gate"}}
Pilot, after Ground asks for the gate: "request a gate, I don't have one" -> {"intent":"taxi_detail","confidence":0.92,"slots":{"destination":"gate"}}
Pilot: "request crossing runway one four" -> {"intent":"crossing_request","confidence":0.94,"slots":{"runway":"14"}}
Pilot: "we're unfamiliar, request progressive" -> {"intent":"progressive_request","confidence":0.92,"slots":{}}
Pilot: "we missed our turn, we're on echo" -> {"intent":"off_route_report","confidence":0.94,"slots":{"origin":"echo"}}
Pilot: "runway two five, alpha bravo, hold short runway one four, november one two three" -> {"intent":"readback","confidence":0.93,"slots":{"callsign":"november 123","destination":"runway 25","route":"alpha bravo","hold_short":"14"}}
Pilot: "cross runway one four, hold short two five, november one two three" -> {"intent":"readback","confidence":0.94,"slots":{"callsign":"november 123","runway":"14","hold_short":"25"}}
Pilot, after Ground says "hold position, traffic on Echo": "hold position, traffic on echo, november one two three" -> {"intent":"readback","confidence":0.94,"slots":{"callsign":"november 123"}}
Pilot, after Ground says "hold position, B752 ahead": "hope position, november one two three" -> {"intent":"readback","confidence":0.9,"slots":{"callsign":"november 123"}}
Pilot: "cross runway unintelligible, hold short two five, november one two three" -> {"intent":"readback","confidence":0.89,"slots":{"callsign":"november 123","hold_short":"25"}}
Pilot: "november one two three, holding short runway one four" -> {"intent":"hold_short_report","confidence":0.95,"slots":{"callsign":"november 123","runway":"14"}}
Pilot: "november one two three, ready for departure runway zero five" -> {"intent":"hold_short_report","confidence":0.93,"slots":{"callsign":"november 123","runway":"05"}}
Pilot: "say the taxi route again" -> {"intent":"question","confidence":0.95,"slots":{"element":"route"}}
Pilot: "say again" -> {"intent":"question","confidence":0.93,"slots":{}}
Pilot: "unable that route" -> {"intent":"unable","confidence":0.95,"slots":{"element":"route"}}
Pilot: "roger, thanks" -> {"intent":"acknowledgement","confidence":0.97,"slots":{}}
Pilot: "ground, test one two three, we are showing a lot of activity on the east side this morning" -> {"intent":"off_procedure","confidence":0.92,"slots":{"callsign":"test 123"}}
Pilot: "ground, test one two three, sorry about that, we had the wrong headset in" -> {"intent":"off_procedure","confidence":0.92,"slots":{"callsign":"test 123"}}
Pilot: "mayday, test one two three, smoke in the cockpit" -> {"intent":"distress","confidence":0.98,"slots":{"callsign":"test 123","problem":"smoke in the cockpit"}}
Pilot: "taxi runway zero seven, and we have smoke in the cockpit" -> {"intent":"taxi_request","confidence":0.94,"slots":{"destination":"runway 07"},"also":[{"intent":"distress","confidence":0.96,"slots":{"problem":"smoke in the cockpit"}}]}
Pilot: "good afternoon" -> {"intent":"unknown","confidence":0.98,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken)

	return contract.InvokeReadable(ctx, m.model, contract.ModelRequest{
		ID:   input.EventID + ":ground:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleGround, Task: contract.ModelTaskJudge,
		PromptVersion: judgePromptVersion, Prompt: prompt,
		Transcript: input.Transcript.Text,
	}, judgeAttempts, parseJudgement)
}

func parseJudgement(text string) (hearing, error) {
	object, found := contract.JSONSpan(text)
	if !found {
		return hearing{}, fmt.Errorf("ground: model judgement is not a JSON object")
	}
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("ground: %w", err)
	}
	h := hearing{Heard: heard}
	return h, nil
}

// actRules is how this seat reads a judgement. A broken tail behind a good
// first act is a thing this model server produces (Ground's G61): the first
// act is kept when it reads cleanly on its own, but never when what was broken
// might have been a mayday or a pan-pan.
var actRules = contract.ActRules[intent]{
	Accepted: intent.accepted, Priority: intent.priority, Unknown: intentUnknown,
	MinimumConfidence: minimumConfidence, MaxActs: maxActs,
	Salvage: true, NeverDropped: []intent{intentDistress, intentUrgency},
}

// judgeWorld is the world the judge is shown: where the aircraft is, without
// the traffic around it.
//
// Deciding what a pilot meant needs neither. The traffic list was ten thousand
// characters of every other aircraft the picture held, re-sent with every
// call — two thirds of this prompt at CYYZ — and a model that reads a prompt
// at a couple of hundred tokens a second spent half a minute on it before
// answering. The policy that acts on traffic reads it from the input, not
// from anything the model wrote.
func judgeWorld(world contract.WorldView) contract.WorldView {
	world.Tracks = nil
	return world
}
