package oceanic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "oceanic-judge-v5"
	minimumConfidence  = 0.65
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

type intent string

const (
	intentRadioCheck     intent = "radio_check"
	intentPositionReport intent = "position_report"
	intentLevelRequest   intent = "level_request"
	intentReadback       intent = "readback"
	// intentOffProcedure is a pilot saying something clear that this seat has
	// no procedural act for — a remark, an observation, a question about
	// something other than what they hold, or information they are
	// volunteering. It is D49's act, and it exists because `unknown` catches
	// almost none of this: measured at Delivery and again at Ground, these
	// same transmissions came back as opening calls and got "go ahead".
	intentOffProcedure intent = "off_procedure"
	intentUnknown      intent = "unknown"
	// intentDistress and intentUrgency are mayday and pan-pan, said or meant.
	intentDistress intent = "distress"
	intentUrgency  intent = "urgency"
	// intentLandingRequest is a pilot asking to land somewhere other than
	// where they are going: back at the field they left, or a diversion.
	intentLandingRequest intent = "landing_request"
)

func (i intent) accepted() bool {
	return i.priority() > 0
}

// priority is the order Oceanic works the acts in one transmission. It is
// a controller rule, not a language judgement, so the model never gets to bury
// a mayday behind the readback or the request it happened to list first.
func (i intent) priority() int {
	switch i {
	case intentDistress:
		return 90
	case intentUrgency:
		return 80
	case intentReadback:
		return 70
	case intentLandingRequest:
		return 60
	case intentPositionReport:
		// The report comes before anything asked with it: a level is given against
		// the level the aircraft reports, and the report is what an oceanic
		// position works from.
		return 50
	case intentLevelRequest:
		return 45
	case intentRadioCheck:
		return 20
	case intentOffProcedure:
		return 12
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

// gatherDesires gives an emergency what the rest of the call asked for.
//
// Over Pueblo DAL1561 said "Mayday, Mayday, Mayday, requesting direct KPUB,
// engine fire both engines". Center's judge filed the mayday as one act and the
// airport as another, only the first was read, and the pilot was asked their
// intentions (C101). Where it is diverting to is what the mayday wants.
// A value read back is not one asked for, so a readback's are left where they are.
func (h *hearing) gatherDesires() {
	if h.Act.Intent == intentDistress || h.Act.Intent == intentUrgency {
		h.Gather([]string{"airport", "runway"}, intentLandingRequest)
	}
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"oceanic_state"`
	Flight       contract.FlightView  `json:"flight"`
	Station      contract.StationView `json:"station"`
	Transcript   contract.Transcript  `json:"transcript"`
}

func (m *Module) judge(ctx context.Context, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	// A call made by pressing one of this position's buttons is already
	// understood: the key names the act. One it no longer offers is judged by
	// its words, as a typed turn is.
	if act, ok := m.pressed(ctx, state, input); ok {
		return hearing{Act: act}, nil
	}
	if m.model == nil {
		return hearing{}, fmt.Errorf("oceanic: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("oceanic: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("oceanic: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside an Oceanic controller, which works
aircraft over open water without radar. Classify the pilot's meaning and extract the values they
said. You do not issue, approve or invent any level, route, clearance or instruction. Never fill
a slot with a value the pilot did not say.

Return exactly one JSON object with this schema:
{"intent":"distress|urgency|landing_request|radio_check|position_report|level_request|readback|unknown","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

Most transmissions are one act, and then omit "also" entirely. When the pilot clearly did
two separate things in one breath, put one in the top-level fields and name the rest in
"also", at most two. Entries in "also" carry an intent and confidence, and slots only when
the pilot actually said a value for one. Do not split one act into two, and never invent an
act to fill "also". A callsign attached to another act is not a separate act, and a readback
is not also an acknowledgement. The controller decides which act it answers first after you
return them.

Intents:
- distress: the pilot declares an emergency: "mayday", "declaring an emergency", "emergency".
  Put what is wrong, if they say it, in the problem slot, and where they want to land in the
  airport and runway slots.
- urgency: "pan pan", or an urgent situation the pilot says is not an emergency.
- landing_request: the pilot asks to land somewhere other than where they are going — to
  return to the airport they left, or to divert. The airport, as said or as its ICAO code if
  they said one, goes in the airport slot; a runway in the runway slot.
- radio_check: the pilot asks for a radio or readability check.
- position_report: the pilot reports where they are, usually with a time, a level, and where
  they are going next. This is the ordinary transmission on an oceanic frequency.
- level_request: the pilot asks for a different level.
- readback: the pilot repeats an instruction they were just given.
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than what they hold, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply
  no procedural act for them. Prefer this over unknown whenever you can tell what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "problem": the nature of an emergency, as said: "engine failure".
- "airport": where a pilot asks to land, as said or as its ICAO code.
- "altitude_ft": the level they say they are at, or are asking for, in feet, digits only.
  "flight level three five zero" is "35000".
- "next_fix": the next position they say they will report, as they said it: "five zero north
  four zero west", "DOGAL".
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "mayday mayday mayday, november one two three, engine failure" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"engine failure"}}
Pilot: "mayday mayday, air canada 21, emergency" -> {"intent":"distress","confidence":0.95,"slots":{}}
Pilot: "pan pan pan pan, november one two three, sick passenger" -> {"intent":"urgency","confidence":0.95,"slots":{"problem":"sick passenger"}}
Pilot: "request return to land runway two four" -> {"intent":"landing_request","confidence":0.93,"slots":{"runway":"24"}}
Pilot: "we'd like to divert to KDTW" -> {"intent":"landing_request","confidence":0.92,"slots":{"airport":"KDTW"}}
Pilot: "gander, november one two three, how do you read" -> {"intent":"radio_check","confidence":0.93,"slots":{}}
Pilot: "gander, november one two three, position five one north five zero west at one two three zero, flight level three five zero, estimating five two north four zero west at one three one five" -> {"intent":"position_report","confidence":0.95,"slots":{"altitude_ft":"35000","next_fix":"five two north four zero west"}}
Pilot: "november one two three, flight level three five zero, next DOGAL" -> {"intent":"position_report","confidence":0.9,"slots":{"altitude_ft":"35000","next_fix":"DOGAL"}}
Pilot: "request flight level three seven zero" -> {"intent":"level_request","confidence":0.94,"slots":{"altitude_ft":"37000"}}
Pilot: "climb and maintain flight level three seven zero, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"altitude_ft":"37000"}}
Pilot: "gander, november one two three, position five one north five zero west at one two three zero, flight level three five zero, next five two north four zero west, request flight level three seven zero" -> {"intent":"position_report","confidence":0.92,"slots":{"altitude_ft":"35000"},"also":[{"intent":"level_request","confidence":0.92,"slots":{"altitude_ft":"37000"}}]}
Pilot: "climb and maintain flight level three seven zero, november one two three, mayday, engine failure" -> {"intent":"readback","confidence":0.85,"slots":{"altitude_ft":"37000"},"also":[{"intent":"distress","confidence":0.96,"slots":{"problem":"engine failure"}}]}
Pilot: "long night ahead" -> {"intent":"unknown","confidence":0.92,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken)

	response, err := m.model.Invoke(ctx, contract.ModelRequest{
		ID:   input.EventID + ":oceanic:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleOceanic, Task: contract.ModelTaskJudge,
		PromptVersion: judgePromptVersion, Prompt: prompt,
		Transcript: input.Transcript.Text,
	})
	if err != nil {
		return hearing{}, err
	}
	return parseJudgement(response.Text)
}

func parseJudgement(text string) (hearing, error) {
	object, found := contract.JSONSpan(text)
	if !found {
		return hearing{}, fmt.Errorf("oceanic: model judgement is not a JSON object")
	}
	return readActs(object)
}

// readActs reads one JSON object as the acts of one transmission.
func readActs(object string) (hearing, error) {
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("oceanic: %w", err)
	}
	h := hearing{Heard: heard}
	h.gatherDesires()
	return h, nil
}

// actRules is how this seat reads a judgement. A broken tail behind a good
// first act is a thing this model server produces (Ground's G61): the first
// act is kept when it reads cleanly on its own, but never when what was broken
// might have been an emergency.
var actRules = contract.ActRules[intent]{
	Accepted: intent.accepted, Priority: intent.priority, Unknown: intentUnknown,
	MinimumConfidence: minimumConfidence, MaxActs: maxActs,
	Salvage: true, NeverDropped: []intent{intentDistress, intentUrgency},
}

// requestedLevel is the level the pilot asked for, in feet, bounded so a
// transcription is not mistaken for a request.
func requestedLevel(spoken string) (int, bool) {
	return contract.SaidFeet(spoken, altitudeFloorFt, altitudeCeilingFt)
}
