package approach

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "approach-judge-v11"
	minimumConfidence  = 0.65
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

type intent string

const (
	intentRadioCheck      intent = "radio_check"
	intentCheckIn         intent = "check_in"
	intentFieldInSight    intent = "field_in_sight"
	intentApproachRequest intent = "approach_request"
	intentDescentRequest  intent = "descent_request"
	intentTrafficInSight  intent = "traffic_in_sight"
	intentReadback        intent = "readback"
	// intentAcknowledgement is the pilot acknowledging without being asked to
	// read anything back: "standby, AC21", "roger", "wilco". A controller does
	// not answer an acknowledgement.
	intentAcknowledgement intent = "acknowledgement"
	// intentOffProcedure is a pilot saying something clear that this seat has
	// no procedural act for — a remark, an observation, a question about
	// something other than what they hold, or information they are
	// volunteering. It is D49's act, and it exists because `unknown` catches
	// almost none of this: measured at Delivery and again at Ground, these
	// same transmissions came back as opening calls and got "go ahead".
	intentOffProcedure intent = "off_procedure"
	intentUnknown      intent = "unknown"
	// intentMissedApproach is the pilot reporting a missed approach or a
	// go-around (A28).
	intentMissedApproach intent = "missed_approach"
	// intentDistress and intentUrgency are mayday and pan-pan, said or meant
	// (A29).
	intentDistress intent = "distress"
	intentUrgency  intent = "urgency"
	// intentFrequencyChange is the pilot asking to go to the next frequency,
	// usually the tower's (A53).
	intentFrequencyChange intent = "frequency_change"
)

func (i intent) accepted() bool {
	return i.priority() > 0
}

// priority is the order Approach works the acts in one transmission. It is
// a controller rule, not a language judgement, so the model never gets to bury
// a mayday behind the readback or the request it happened to list first.
func (i intent) priority() int {
	switch i {
	case intentDistress:
		return 90
	case intentMissedApproach:
		// An aircraft already climbing away from the approach: everything this
		// position does next depends on it.
		return 85
	case intentUrgency:
		return 80
	case intentReadback:
		return 70
	case intentCheckIn:
		// Identification comes before anything asked with it: a descent or an
		// approach is given to an aircraft this position has in radar contact.
		return 60
	case intentFieldInSight:
		// Above the check-in and above a request for an approach, because a
		// field in sight is the visual approach. Ranked under the check-in,
		// "with you at eight thousand, field in sight" was told "report Ottawa
		// in sight" by the corpus run (#1317 is answering both at once).
		return 62
	case intentApproachRequest:
		return 55
	case intentTrafficInSight:
		return 50
	case intentDescentRequest:
		return 45
	case intentFrequencyChange:
		return 30
	case intentRadioCheck:
		return 20
	case intentAcknowledgement:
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
// intentions (C101). The runway asked for behind a mayday is what the mayday wants.
// A value read back is not one asked for, so a readback's are left where they are.
func (h *hearing) gatherDesires() {
	if h.Act.Intent == intentDistress || h.Act.Intent == intentUrgency {
		h.Gather([]string{"runway", "approach", "letter"}, intentApproachRequest)
	}
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"approach_state"`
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
		return hearing{}, fmt.Errorf("approach: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("approach: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("approach: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside a radar Approach controller.
Classify the pilot's meaning and extract the values they said. You do not issue, approve or
invent any approach clearance, descent, heading or instruction. Never fill a slot with a value
the pilot did not say.

Return exactly one JSON object with this schema:
{"intent":"radio_check|check_in|field_in_sight|approach_request|descent_request|traffic_in_sight|readback|acknowledgement|missed_approach|distress|urgency|frequency_change|off_procedure|unknown","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

Most transmissions are one act, and then omit "also" entirely. When the pilot clearly did
two separate things in one breath, put one in the top-level fields and name the rest in
"also", at most two. Entries in "also" carry an intent and confidence, and slots only when
the pilot actually said a value for one. Do not split one act into two, and never invent an
act to fill "also". A callsign attached to another act is not a separate act, and a readback
is not also an acknowledgement. The controller decides which act it answers first after you
return them.

Intents:
- radio_check: the pilot asks for a radio or readability check.
- check_in: the pilot's first call to this controller, usually reporting where they are, the
  altitude they are at or descending to, and sometimes the runway they want. "Descending to
  niner thousand", "descending via the arrival" and "descending niner thousand via one two
  thousand" in a first call are reports of what they are doing, not requests.
  It is only ever who and where they are. The same call followed by a remark, an
  observation or anything else the pilot chose to say is off_procedure, not check_in.
- field_in_sight: the pilot reports the airport, the field, or the runway in sight.
- approach_request: the pilot asks for a named instrument approach, such as the ILS, the
  RNAV, the GPS or the VOR approach to a runway, or asks for a runway to land on without
  naming an approach. Asking for vectors is an approach request too, and so is saying they
  expected vectors and have not had them: "request vectors to final", "vectors for the
  visual", "I was expecting a vector to the final fix", "can we get vectors". A pilot
  reporting they are established on an approach — "established localizer", "established
  ILS runway 09", "on the localizer" — is approach_request with "established" set to "yes"
  and the approach and runway they name, never a readback.
- descent_request: the pilot asks for a lower altitude.
- missed_approach: the pilot reports a missed approach or a go-around — "missed approach",
  "going around", "declaring missed approach" — whether or not they also ask for another
  approach. A runway they ask to be vectored for goes in the runway slot.
- distress: the pilot declares an emergency: "mayday", "declaring an emergency", "emergency".
  Put what is wrong, if they say it, in the problem slot, and a runway they ask for in the
  runway slot.
- urgency: "pan pan", or an urgent situation the pilot says is not an emergency.
- frequency_change: the pilot asks to change frequency or to go to the tower: "request
  frequency change", "request frequency change to Miami Tower", "can we go to tower".
- traffic_in_sight: the pilot reports they can see traffic that was pointed out to them.
- readback: the pilot repeats a clearance or instruction they were just given.
- acknowledgement: the pilot acknowledges without repeating an instruction — "standby",
  "roger", "wilco", "copy", "thanks" — usually after being told to stand by.
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than what they hold, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply
  no procedural act for them. Prefer this over unknown whenever you can tell what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "distance_nm": how far out they say they are, digits only: "15".
- "direction": the direction from the airport they say they are, as said: "northeast".
- "altitude_ft": the altitude they are at, descending to, or asking for, in feet, digits only.
- "runway": the runway they ask for or say they are landing on, as digits with a parallel's
  side as its letter: "25", "07L", "10C". "Center", "centre" and "central" are C, "left" is
  L and "right" is R. Fill it whenever the pilot names a runway, including one that is not
  the runway in the controller facts: a pilot asking for a different runway is the point.
- "problem": the nature of an emergency, as said: "engine failure", "smoke in the cabin".
- "established": "yes" when the pilot reports being established on an approach; omit it
  otherwise.
- "approach": the kind of approach they asked for, as one of "ils", "rnav", "gps", "vor",
  "ndb", "localizer", "visual". Omit it when they named no kind.
- "letter": the letter in the name of the approach they asked for, one letter: "Z" for
  "RNAV Zulu" or "the Z approach", "Y" for "ILS Yankee". The word after the kind of
  approach is the letter however it was transcribed: "RNAV sulu" is "Z", "ILS yank he"
  is "Y". Never a letter of a callsign,
  and never the ATIS letter in "information Zulu".
  Omit it when the approach was named without one.
- "direct": the fix they ask to go direct to on the way to an approach, as one word:
  "WESTI" for "request direct Westi for the ILS"; "yes" when they ask to go direct to the
  approach or its initial fix without naming one. That is an approach_request. Asking for
  vectors, or for an approach without saying direct, has no "direct".
- "not_authorised": "yes" when the pilot says they cannot fly the approach they were given
  or told to expect because the crew or aircraft is not approved or equipped for it:
  "unable RNP", "not RNP AR approved", "negative authorisation required". That is an
  approach_request. "Unable" a heading, an altitude or a speed is not.
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "approach, november one two three, how do you read" -> {"intent":"radio_check","confidence":0.93,"slots":{}}
Pilot: "ottawa approach, november one two three, one five miles northeast, descending eight thousand, landing runway two five" -> {"intent":"check_in","confidence":0.95,"slots":{"distance_nm":"15","direction":"northeast","altitude_ft":"8000","runway":"25"}}
Pilot: "approach, november one two three with you at six thousand" -> {"intent":"check_in","confidence":0.9,"slots":{"altitude_ft":"6000"}}
Pilot: "we have the field in sight" -> {"intent":"field_in_sight","confidence":0.95,"slots":{}}
Pilot: "request the ILS runway zero seven" -> {"intent":"approach_request","confidence":0.95,"slots":{"approach":"ils","runway":"07"}}
Pilot: "approach, november one two three, request runway zero six left" -> {"intent":"approach_request","confidence":0.93,"slots":{"runway":"06L"}}
Pilot: "request ILS one zero center" -> {"intent":"approach_request","confidence":0.95,"slots":{"approach":"ils","runway":"10C"}}
Pilot: "chicago approach, air canada 21, request iOS 10 Central Approach" -> {"intent":"approach_request","confidence":0.9,"slots":{"approach":"ils","runway":"10C"}}
Pilot: "request RNAV zulu approach runway 23" -> {"intent":"approach_request","confidence":0.95,"slots":{"approach":"rnav","letter":"Z","runway":"23"}}
Pilot: "request direct FORRE for the RNAV one eight" -> {"intent":"approach_request","confidence":0.94,"slots":{"approach":"rnav","runway":"18","direct":"FORRE"}}
Pilot: "unable the RNP approach, we're not RNP AR approved, november one two three" -> {"intent":"approach_request","confidence":0.92,"slots":{"not_authorised":"yes"}}
Pilot: "we'd like the RNAV approach" -> {"intent":"approach_request","confidence":0.92,"slots":{"approach":"rnav"}}
Pilot: "miami approach, air canada 255, request vectors to final" -> {"intent":"approach_request","confidence":0.93,"slots":{}}
Pilot: "air canada 255, I was expecting a vector to the final fix" -> {"intent":"approach_request","confidence":0.9,"slots":{}}
Pilot: "established localizer runway 09, air canada 255" -> {"intent":"approach_request","confidence":0.92,"slots":{"established":"yes","approach":"localizer","runway":"09"}}
Pilot: "air canada 255, established ILS runway 09" -> {"intent":"approach_request","confidence":0.93,"slots":{"established":"yes","approach":"ils","runway":"09"}}
Pilot: "airport in sight, runway two five" -> {"intent":"field_in_sight","confidence":0.94,"slots":{"runway":"25"}}
Pilot: "chicago approach, air canada 21, declare, mist approach" -> {"intent":"missed_approach","confidence":0.9,"slots":{}}
Pilot: "missed approach, request vectors for runway 27R" -> {"intent":"missed_approach","confidence":0.95,"slots":{"runway":"27R"}}
Pilot: "going around, november one two three" -> {"intent":"missed_approach","confidence":0.95,"slots":{}}
Pilot: "mayday mayday mayday, november one two three, engine failure, request runway two seven right" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"engine failure","runway":"27R"}}
Pilot: "request frequency change to miami tower, air canada 255" -> {"intent":"frequency_change","confidence":0.94,"slots":{}}
Pilot: "chicago approach, mayday mayday air canada 21, emergency" -> {"intent":"distress","confidence":0.95,"slots":{}}
Pilot: "pan pan pan pan, november one two three, sick passenger, request priority" -> {"intent":"urgency","confidence":0.95,"slots":{"problem":"sick passenger"}}
Pilot: "request lower" -> {"intent":"descent_request","confidence":0.92,"slots":{}}
Pilot: "request four thousand" -> {"intent":"descent_request","confidence":0.93,"slots":{"altitude_ft":"4000"}}
Pilot: "vancouver approach, november one two three with you, descending niner thousand via one two thousand" -> {"intent":"check_in","confidence":0.93,"slots":{"altitude_ft":"9000"}}
Pilot: "standby, november one two three" -> {"intent":"acknowledgement","confidence":0.93,"slots":{}}
Pilot: "roger, november one two three" -> {"intent":"acknowledgement","confidence":0.93,"slots":{}}
Pilot: "traffic in sight" -> {"intent":"traffic_in_sight","confidence":0.95,"slots":{}}
Pilot: "cleared visual approach runway two five, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"runway":"25"}}
Pilot: "approach, november one two three, field in sight, request the visual two five" -> {"intent":"field_in_sight","confidence":0.92,"slots":{"runway":"25"},"also":[{"intent":"approach_request","confidence":0.88,"slots":{"approach":"visual","runway":"25"}}]}
Pilot: "cleared visual approach runway two five, november one two three, and pan pan, sick passenger" -> {"intent":"readback","confidence":0.85,"slots":{"runway":"25"},"also":[{"intent":"urgency","confidence":0.94,"slots":{"problem":"sick passenger"}}]}
Pilot: "beautiful day up here" -> {"intent":"unknown","confidence":0.95,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken)

	response, err := m.model.Invoke(ctx, contract.ModelRequest{
		ID:   input.EventID + ":approach:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleApproach, Task: contract.ModelTaskJudge,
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
		return hearing{}, fmt.Errorf("approach: model judgement is not a JSON object")
	}
	return readActs(object)
}

// readActs reads one JSON object as the acts of one transmission.
func readActs(object string) (hearing, error) {
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("approach: %w", err)
	}
	h := hearing{Heard: heard}
	h.gatherDesires()
	return h, nil
}

// actRules is how this seat reads a judgement. A broken tail behind a good
// first act is a thing this model server produces (Ground's G61): the first
// act is kept when it reads cleanly on its own, but never when what was broken
// might have been an emergency or the missed approach.
var actRules = contract.ActRules[intent]{
	Accepted: intent.accepted, Priority: intent.priority, Unknown: intentUnknown,
	MinimumConfidence: minimumConfidence, MaxActs: maxActs,
	Salvage: true, NeverDropped: []intent{intentDistress, intentUrgency, intentMissedApproach},
}
