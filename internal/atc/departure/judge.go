package departure

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "departure-judge-v7"
	minimumConfidence  = 0.65
	// judgeAttempts is how many times one transmission is put to the model
	// before the turn becomes a "say again". Two, and only for an answer that
	// could not be read at all.
	judgeAttempts = 2
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

// intent is the meaning Departure accepts from a pilot.
type intent string

const (
	intentRadioCheck      intent = "radio_check"
	intentCheckIn         intent = "check_in"
	intentAltitudeRequest intent = "altitude_request"
	intentVectorRequest   intent = "vector_request"
	intentResumeOwnNav    intent = "resume_own_navigation"
	intentTrafficInSight  intent = "traffic_in_sight"
	intentReadback        intent = "readback"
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

// priority is the order Departure works the acts in one transmission. It is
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
	case intentCheckIn:
		// Identification comes before anything asked with it: a climb, a vector or
		// a return is given to an aircraft this position has in radar contact.
		return 50
	case intentAltitudeRequest:
		return 45
	case intentVectorRequest:
		return 44
	case intentResumeOwnNav:
		return 43
	case intentTrafficInSight:
		return 40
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
// intentions (C101). A return to land behind a mayday is what the mayday wants.
// A value read back is not one asked for, so a readback's are left where they are.
func (h *hearing) gatherDesires() {
	if h.Act.Intent == intentDistress || h.Act.Intent == intentUrgency {
		h.Gather([]string{"airport", "runway"}, intentLandingRequest)
	}
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"departure_state"`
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
		return hearing{}, fmt.Errorf("departure: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("departure: encode judge context: %w", err)
	}
	// The transmission again, on its own line, in the shape the examples above
	// are written in.
	//
	// It is already inside the facts, nested under "transcript" among the state
	// and the station, and that was not enough: the model read the whole prompt
	// as a briefing and asked for the pilot's words as if they were still to
	// come — "the actual input transcript from the pilot is missing" — on three
	// of four turns of a live departure, so the aircraft was never identified,
	// never vectored and never handed over. The same prompt sometimes works,
	// which is worse than if it never did.
	//
	// So the thing being judged is said last, plainly, in the same "Pilot:"
	// form as every example, and the reply is the object that follows. JSON
	// encoded rather than quoted, because a transcript is speech and speech
	// contains quotation marks.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("departure: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside a radar Departure controller.
Classify the pilot's meaning and extract the values they said. You do not issue, approve or
invent any climb, heading, clearance or instruction. Never fill a slot with a value the pilot
did not say.

Return exactly one JSON object with this schema:
{"intent":"distress|urgency|landing_request|radio_check|check_in|altitude_request|vector_request|resume_own_navigation|traffic_in_sight|readback|unknown","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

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
- check_in: the pilot's first call to this position after takeoff. Often it reports the
  altitude they are passing and the altitude they were cleared to, but it does not have to
  report anything at all: "with you", "checking in", "departing runway two five", and a
  callsign alone are all check-ins. If the controller has not identified this aircraft yet —
  "identified" is absent or false in the facts — an opening call that asks for nothing is a
  check_in rather than a readback, whatever else is in it.
  It is only ever who and where they are. The same call followed by a remark, an
  observation or anything else the pilot chose to say is off_procedure, not check_in.
- altitude_request: the pilot asks for a different altitude, higher or lower.
- vector_request: the pilot asks to be turned toward where they are going, or asks for
  direct: "request vectors on course", "request direct", "can we go direct".
- resume_own_navigation: the pilot asks to fly their own route again, or says they are
  resuming it: "request own navigation", "resuming own navigation", "own nav".
- traffic_in_sight: the pilot reports they can see traffic that was pointed out to them.
- readback: the pilot repeats an instruction they were just given. A heading is an
  instruction like any other, so a pilot saying a heading back is a readback and not a
  request: "fly heading two five zero" said by the pilot is them reading one back, and so
  is a transmission that is a heading and a callsign and little else. The transcription
  drops and mangles short words; judge what they evidently said.
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than what they hold, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply
  no procedural act for them. Prefer this over unknown whenever you can tell what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "problem": the nature of an emergency, as said: "engine failure".
- "airport": where a pilot asks to land, as said or as its ICAO code.
- "passing_altitude_ft": the altitude they say they are passing now, in feet, digits only.
- "altitude_ft": the altitude they are climbing to or asking for, in feet, digits only.
  "flight level two three zero" is "23000", "eight thousand" is "8000".
- "heading_deg": the heading they say, in degrees, digits only, 1 to 360. "heading two five
  zero" is "250", "heading zero niner zero" is "090".
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "mayday mayday mayday, november one two three, engine failure" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"engine failure"}}
Pilot: "mayday mayday, air canada 21, emergency" -> {"intent":"distress","confidence":0.95,"slots":{}}
Pilot: "pan pan pan pan, november one two three, sick passenger" -> {"intent":"urgency","confidence":0.95,"slots":{"problem":"sick passenger"}}
Pilot: "request return to land runway two four" -> {"intent":"landing_request","confidence":0.93,"slots":{"runway":"24"}}
Pilot: "we'd like to divert to KDTW" -> {"intent":"landing_request","confidence":0.92,"slots":{"airport":"KDTW"}}
Pilot, offered KBUF: "affirm, we'll take that" -> {"intent":"landing_request","confidence":0.93,"slots":{"airport":"KBUF"}}
Pilot: "departure, november one two three, how do you read" -> {"intent":"radio_check","confidence":0.93,"slots":{}}
Pilot: "ottawa departure, november one two three, passing two thousand for five thousand" -> {"intent":"check_in","confidence":0.95,"slots":{"passing_altitude_ft":"2000","altitude_ft":"5000"}}
Pilot: "departure, november one two three with you climbing five thousand" -> {"intent":"check_in","confidence":0.92,"slots":{"altitude_ft":"5000"}}
Pilot: "ottawa departure november one two three with you" -> {"intent":"check_in","confidence":0.93,"slots":{}}
Pilot: "ottawa departure november one two three departing runway two five" -> {"intent":"check_in","confidence":0.93,"slots":{}}
Pilot: "ottawa departure november one two three climbing five thousand via three thousand" -> {"intent":"check_in","confidence":0.9,"slots":{"altitude_ft":"5000"}}
Pilot: "request higher, flight level two three zero" -> {"intent":"altitude_request","confidence":0.94,"slots":{"altitude_ft":"23000"}}
Pilot: "traffic in sight" -> {"intent":"traffic_in_sight","confidence":0.95,"slots":{}}
Pilot: "climb and maintain eight thousand, november one two three" -> {"intent":"readback","confidence":0.94,"slots":{"altitude_ft":"8000"}}
Pilot: "request vectors on course, november one two three" -> {"intent":"vector_request","confidence":0.94,"slots":{}}
Pilot: "can we go direct, november one two three" -> {"intent":"vector_request","confidence":0.92,"slots":{}}
Pilot: "fly heading two five zero, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"heading_deg":"250"}}
Pilot: "I heading 250 november one two three" -> {"intent":"readback","confidence":0.9,"slots":{"heading_deg":"250"}}
Pilot: "request own navigation, november one two three" -> {"intent":"resume_own_navigation","confidence":0.94,"slots":{}}
Pilot: "resuming own navigation" -> {"intent":"resume_own_navigation","confidence":0.95,"slots":{}}
Pilot: "ottawa departure, november one two three, passing two thousand for five thousand, request vectors on course" -> {"intent":"check_in","confidence":0.93,"slots":{"passing_altitude_ft":"2000","altitude_ft":"5000"},"also":[{"intent":"vector_request","confidence":0.9}]}
Pilot: "climb and maintain eight thousand, november one two three, and we have an engine fire" -> {"intent":"readback","confidence":0.85,"slots":{"altitude_ft":"8000"},"also":[{"intent":"distress","confidence":0.95,"slots":{"problem":"engine fire"}}]}
Pilot: "any chance of a shortcut later" -> {"intent":"unknown","confidence":0.9,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken) + `
-> `

	// Asked twice at most, and only when the answer could not be read.
	//
	// Delivery has had this since it met the same thing: a provider that
	// returns no JSON object at all has not judged anything — it has failed to
	// answer, the way a dropped connection fails to answer — and the safe
	// outcome for that is "say again". Correct, and useless to a pilot checking
	// in, because "say again" is also what they get for being unintelligible
	// and they have no way to tell the two apart.
	//
	// The configured model answers a judgement with prose often enough to lose
	// a whole departure: three of four turns on one flight, each one a normal
	// check-in, and the aircraft was never identified. It is not deterministic
	// either — the identical prompt has come back both ways — so the second ask
	// is worth making before giving up on the turn.
	//
	// Under an ID of its own, so the shared completion cache does not hand back
	// the same unreadable text. A provider error is not retried: that is a
	// timeout or an outage, and internal/llm already bounds those.
	return contract.InvokeReadable(ctx, m.model, contract.ModelRequest{
		ID:   input.EventID + ":departure:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleDeparture, Task: contract.ModelTaskJudge,
		PromptVersion: judgePromptVersion, Prompt: prompt,
		Transcript: input.Transcript.Text,
	}, judgeAttempts, parseJudgement)
}

// parseJudgement reads the judgement out of whatever the model wrote around it.
//
// The last object, and not the first. A model that reconsiders emits an object,
// argues with itself in prose, and emits a corrected one, and its answer is the
// one it finished on. Taking everything from the first brace to the last, which
// is what this did, spans both objects and the prose between them, decodes as
// nothing, and becomes a "say again" at a pilot who was perfectly clear. The
// heading readback on the flight this was found on failed exactly that way.
func parseJudgement(text string) (hearing, error) {
	candidates := contract.JSONObjects(text)
	if len(candidates) == 0 {
		// No object closes, which is what a broken quote in the acts behind the
		// first looks like: the string it opened runs to the end of the reply.
		// The span from the first brace to the last is still one object with a
		// broken tail, and reading it may keep the act in front.
		object, found := contract.JSONSpan(text)
		if !found {
			return hearing{}, fmt.Errorf("departure: model judgement is not a JSON object")
		}
		return readActs(object)
	}
	var lastErr error
	for _, candidate := range slices.Backward(candidates) {
		heard, err := readActs(candidate)
		if err != nil {
			lastErr = err
			continue
		}
		return heard, nil
	}
	return hearing{}, lastErr
}

// readActs reads one JSON object as the acts of one transmission.
func readActs(object string) (hearing, error) {
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("departure: %w", err)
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
