package center

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "center-judge-v18"
	minimumConfidence  = 0.65
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

type intent string

const (
	intentRadioCheck      intent = "radio_check"
	intentCheckIn         intent = "check_in"
	intentAltitudeRequest intent = "altitude_request"
	intentTrafficInSight  intent = "traffic_in_sight"
	intentReadback        intent = "readback"
	intentFrequencyChange intent = "frequency_change_request"
	// intentDirectRequest is the pilot asking to fly straight to a fix (C33).
	intentDirectRequest intent = "direct_request"
	// intentSayAgain is the pilot asking this controller to repeat what it
	// just said. It is not a transmission in doubt on this side — the pilot's
	// words arrived — so it is not "say again" back; it is the last
	// transmission, said again.
	intentSayAgain intent = "say_again"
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
	// intentWeatherDeviation is the pilot asking to leave their route around
	// weather, by deviation or by vectors (C41).
	intentWeatherDeviation intent = "weather_deviation"
	// intentStandingBy is the pilot telling this controller to wait — "stand
	// by", "wait one". They will call back; a reply is talking over them.
	intentStandingBy intent = "standing_by"
	// intentOnCourse is the pilot reporting they are back on course or now
	// proceeding direct to a fix: what a "when able proceed direct" or "advise
	// when able to proceed on course" was waiting to hear (C71).
	intentOnCourse intent = "on_course"
)

func (i intent) accepted() bool {
	return i.priority() > 0
}

// priority is the order Center works the acts in one transmission. It is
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
		return 62
	case intentWeatherDeviation:
		return 60
	case intentAltitudeRequest:
		// Above the check-in. "Flight level two three zero, request flight level
		// three five zero" was climbed on main; ranked under the check-in it was
		// told only "radar contact" and had to ask again (#1317 is answering both
		// at once).
		return 56
	case intentCheckIn:
		// Identification comes before a direct or anything below it.
		return 55
	case intentDirectRequest:
		return 48
	case intentOnCourse:
		return 45
	case intentTrafficInSight:
		return 42
	case intentSayAgain:
		return 40
	case intentFrequencyChange:
		return 30
	case intentRadioCheck:
		return 20
	case intentStandingBy:
		return 15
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
// position will deal with them (contract.Heard), and what Center adds to it.
type hearing struct {
	contract.Heard[intent]
}

func (h *hearing) primary() judgement { return h.Primary(intentUnknown) }

// gatherDesires gives an emergency what the rest of the call asked for.
//
// Over Pueblo DAL1561 said "Mayday, Mayday, Mayday, requesting direct KPUB,
// engine fire both engines". Center's judge filed the mayday as one act and the
// airport as another, only the first was read, and the pilot was asked their
// intentions (C101). What it wants is part of the mayday (FAA JO 7110.65 10-2-1).
// A value read back is not one asked for, so a readback's are left where they are.
func (h *hearing) gatherDesires() {
	if h.Act.Intent == intentDistress || h.Act.Intent == intentUrgency {
		h.Gather([]string{"airport", "runway", "fix"}, intentLandingRequest, intentDirectRequest)
	}
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"center_state"`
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
		return hearing{}, fmt.Errorf("center: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("center: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("center: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside an enroute Center controller.
Classify the pilot's meaning and extract the values they said. You do not issue, approve or
invent any altitude, route, clearance or instruction. Never fill a slot with a value the pilot
did not say.

Return exactly one JSON object with this schema:
{"intent":"distress|urgency|landing_request|radio_check|check_in|altitude_request|traffic_in_sight|readback|frequency_change_request|direct_request|weather_deviation|standing_by|on_course|say_again|off_procedure|unknown","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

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
  Also a pilot taking the airport this controller offered, which is "offered" under
  "emergency" in the controller facts — "affirm, we'll take that", "we'll go there". Then
  that identifier is the airport slot.
- radio_check: the pilot asks for a radio or readability check.
- check_in: the pilot's first call to this controller, usually reporting the level they are at
  or climbing or descending to. A first call naming a level with "climb" or "descend" is a
  check_in even when the transcriber dropped the "-ing"; a request says "request".
  It is only ever who and where they are. The same call followed by a remark, an
  observation or anything else the pilot chose to say is off_procedure, not check_in.
- altitude_request: the pilot asks for a different level, higher or lower.
- traffic_in_sight: the pilot reports they can see traffic that was pointed out to them.
- readback: the pilot repeats an instruction they were just given.
- frequency_change_request: the pilot asks to change frequency or to be handed to the next
  controller, such as approach or the next center.
- direct_request: the pilot asks to fly straight to a named fix or waypoint — "request direct
  ANTEG", "any chance of a shortcut direct to BUDEX". Also a pilot off their route or arrival
  asking to go back onto it without naming a fix — "request rejoin the arrival", "back to the
  STAR", "request heading 160 back to arrival", "clear of weather, request to resume the
  arrival": the fix slot is omitted, and a heading they named goes in the heading slot.
- weather_deviation: the pilot asks to leave their route because of weather — a deviation
  left or right, a heading around cells, or vectors around weather.
- on_course: the pilot reports they are back on course, or are now proceeding direct to a fix —
  "back on course", "proceeding direct PKP", "direct to papa kilo papa". It answers a deviation
  or a "when able proceed direct" and asks for nothing; the fix goes in the fix slot. A pilot
  asking to go direct ("request direct", "any chance direct") is direct_request.
- standing_by: the pilot tells the controller to wait — "stand by", "standby", "wait one" —
  and nothing else.
- say_again: the pilot asks the controller to repeat what the controller just said — "say
  again", "repeat the last transmission", "didn't copy that", "say again the frequency".
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than what they hold, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply
  no procedural act for them. Prefer this over unknown whenever you can tell what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "heading": a heading the pilot reports they are flying, digits only: "270".
- "problem": the nature of an emergency, as said: "engine failure".
- "airport": where a pilot asks to land, as said or as its ICAO code.
- "altitude_ft": the level they are at or asking for, in feet, digits only. A flight level is
  its number times one hundred: "flight level three five zero" and "flight level 350" are
  "35000", "flight level 150" is "15000". "one two thousand" is "12000".
- "direction": for an altitude_request that names no level, "lower" or "higher" — the way they
  want to go. "request lower", "any chance of descent", "when can we expect lower" are "lower".
  For a weather_deviation, "left" or "right" when they named a side; omitted when they did not.
- "fix": for a direct_request, an on_course report, or a readback of a direct, the fix they named as its published
  identifier in capital letters. A fix spelled phonetically is its letters: "alpha november
  tango echo golf" is "ANTEG".
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "mayday mayday mayday, november one two three, engine failure" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"engine failure"}}
Pilot: "mayday mayday, air canada 21, emergency" -> {"intent":"distress","confidence":0.95,"slots":{}}
Pilot: "pan pan pan pan, november one two three, sick passenger" -> {"intent":"urgency","confidence":0.95,"slots":{"problem":"sick passenger"}}
Pilot: "request return to land runway two four" -> {"intent":"landing_request","confidence":0.93,"slots":{"runway":"24"}}
Pilot: "we'd like to divert to KDTW" -> {"intent":"landing_request","confidence":0.92,"slots":{"airport":"KDTW"}}
Pilot, offered KBUF: "affirm, we'll take that" -> {"intent":"landing_request","confidence":0.93,"slots":{"airport":"KBUF"}}
Pilot: "center, november one two three, how do you read" -> {"intent":"radio_check","confidence":0.93,"slots":{}}
Pilot: "montreal center, november one two three, flight level two three zero" -> {"intent":"check_in","confidence":0.95,"slots":{"altitude_ft":"23000"}}
Pilot: "center, november one two three with you" -> {"intent":"check_in","confidence":0.9,"slots":{}}
Pilot: "toronto centre, air canada two one, climbing flight level three seven zero, passing one seven thousand" -> {"intent":"check_in","confidence":0.95,"slots":{"altitude_ft":"37000"}}
Pilot: "center air canada 21, climb, flight level, 150" -> {"intent":"check_in","confidence":0.92,"slots":{"altitude_ft":"15000"}}
Pilot: "request flight level three five zero" -> {"intent":"altitude_request","confidence":0.94,"slots":{"altitude_ft":"35000"}}
Pilot: "request descent to one two thousand" -> {"intent":"altitude_request","confidence":0.93,"slots":{"altitude_ft":"12000"}}
Pilot: "center, november one two three, request lower" -> {"intent":"altitude_request","confidence":0.92,"slots":{"direction":"lower"}}
Pilot: "november one two three, when can we expect lower" -> {"intent":"altitude_request","confidence":0.9,"slots":{"direction":"lower"}}
Pilot: "any chance of higher for the ride" -> {"intent":"altitude_request","confidence":0.88,"slots":{"direction":"higher"}}
Pilot: "center, november one two three, request frequency change to approach" -> {"intent":"frequency_change_request","confidence":0.93,"slots":{}}
Pilot: "center, november one two three, say again" -> {"intent":"say_again","confidence":0.93,"slots":{}}
Pilot: "november one two three, repeat last transmission please" -> {"intent":"say_again","confidence":0.92,"slots":{}}
Pilot: "toronto center, air canada 21, with you, flying heading 270 to avoid traffic, flight level 12000" -> {"intent":"check_in","confidence":0.94,"slots":{"altitude_ft":"12000","heading":"270"}}
Pilot: "request resume own navigation" -> {"intent":"direct_request","confidence":0.92,"slots":{}}
Pilot: "montreal center, air canada two one, request direct ANTEG" -> {"intent":"direct_request","confidence":0.94,"slots":{"fix":"ANTEG"}}
Pilot: "any chance of direct alpha november tango echo golf" -> {"intent":"direct_request","confidence":0.9,"slots":{"fix":"ANTEG"}}
Pilot: "proceed direct ANTEG, air canada two one" -> {"intent":"readback","confidence":0.94,"slots":{"fix":"ANTEG"}}
Pilot: "miami center, air canada two one, request descend via the arrival" -> {"intent":"altitude_request","confidence":0.9,"slots":{"direction":"lower"}}
Pilot: "center, november one two three, request deviation left of course for weather" -> {"intent":"weather_deviation","confidence":0.94,"slots":{"direction":"left"}}
Pilot: "request twenty degrees right for weather, november one two three" -> {"intent":"weather_deviation","confidence":0.92,"slots":{"direction":"right"}}
Pilot: "air canada two one, request radar vectors around the weather ahead" -> {"intent":"weather_deviation","confidence":0.92,"slots":{}}
Pilot: "miami center, air canada two one, clear of weather, request direct RECEK" -> {"intent":"direct_request","confidence":0.93,"slots":{"fix":"RECEK"}}
Pilot: "we can accept left, air canada two one" -> {"intent":"weather_deviation","confidence":0.88,"slots":{"direction":"left"}}
Pilot: "standby, air canada two one" -> {"intent":"standing_by","confidence":0.93,"slots":{}}
Pilot: "center air canada 21, direct to papa kilo papa" -> {"intent":"on_course","confidence":0.92,"slots":{"fix":"PKP"}}
Pilot: "air canada 21 is back on course" -> {"intent":"on_course","confidence":0.94,"slots":{}}
Pilot: "traffic in sight" -> {"intent":"traffic_in_sight","confidence":0.95,"slots":{}}
Pilot: "climb and maintain flight level three five zero, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"altitude_ft":"35000"}}
Pilot: "montreal center, november one two three, flight level two three zero, request flight level three five zero" -> {"intent":"check_in","confidence":0.93,"slots":{"altitude_ft":"23000"},"also":[{"intent":"altitude_request","confidence":0.92,"slots":{"altitude_ft":"35000"}}]}
Pilot: "descend flight level two four zero, november one two three, mayday, smoke in the cabin" -> {"intent":"readback","confidence":0.85,"slots":{"altitude_ft":"24000"},"also":[{"intent":"distress","confidence":0.96,"slots":{"problem":"smoke in the cabin"}}]}
Pilot: "any word on the ride reports ahead" -> {"intent":"unknown","confidence":0.9,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.
` + offArrivalNote(state) + `
Pilot: ` + string(spoken)

	response, err := m.model.Invoke(ctx, contract.ModelRequest{
		ID:   input.EventID + ":center:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleCenter, Task: contract.ModelTaskJudge,
		PromptVersion: judgePromptVersion, Prompt: prompt,
		Transcript: input.Transcript.Text,
	})
	if err != nil {
		return hearing{}, err
	}
	return parseJudgement(response.Text)
}

// offArrivalNote is what the judge is told, beside the words, about an aircraft
// a deviation took off its arrival while it owes no readback.
//
// Into Punta Cana "request heading 160, continue descending via standard
// arrival procedure" was transcribed "Press heading 160 …", and with its
// "request" gone it reads exactly like a readback (C90, #1391). The state says
// nothing is waiting for one, but a rule about that among the intents did not
// move the model. It is said only where Center can act on it, so every other
// transmission is judged by the prompt without it.
func offArrivalNote(state State) string {
	if _, owed := owedReadback(state); owed || !state.ViaCancelled {
		return ""
	}
	return `
This aircraft is off its arrival and wants to go back onto it. The transcriber often garbles
the word "request" at the start of a call. A heading said together with the arrival is
therefore direct_request, with the heading in its slot:
Pilot: "press heading 210, continue descend via the arrival" -> {"intent":"direct_request","confidence":0.92,"slots":{"heading":"210"}}
A level said back, with no heading and no arrival, is still a readback:
Pilot: "descend flight level 190, november one two three" -> {"intent":"readback","confidence":0.94,"slots":{"altitude_ft":"19000"}}
`
}

func parseJudgement(text string) (hearing, error) {
	object, found := contract.JSONSpan(text)
	if !found {
		return hearing{}, fmt.Errorf("center: model judgement is not a JSON object")
	}
	return readActs(object)
}

// readActs reads one JSON object as the acts of one transmission, and gives an
// emergency what the rest of the call asked for.
func readActs(object string) (hearing, error) {
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("center: %w", err)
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
