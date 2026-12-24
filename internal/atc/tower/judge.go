package tower

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	judgePromptVersion = "tower-judge-v8"
	minimumConfidence  = 0.65
)

// JudgePromptVersion identifies the production language boundary exercised by
// a recorded real-model acceptance run.
func JudgePromptVersion() string { return judgePromptVersion }

// intent is the meaning Tower accepts from a pilot. The list is Tower's alone:
// another controller hears different things and owns its own.
type intent string

const (
	// Distress and urgency are separate because FAA JO 7110.65 10-1-1
	// distinguishes Mayday from Pan-Pan, and only distress receives the
	// priority of 2-1-4. The words themselves are not required: fire or smoke
	// is distress when the pilot omits "Mayday". Tower had neither (#1312), so
	// a mayday on short final was heard as whatever else the call said.
	intentDistress intent = "distress"
	intentUrgency  intent = "urgency"

	intentRadioCheck       intent = "radio_check"
	intentContact          intent = "contact"
	intentDepartureRequest intent = "departure_request"
	intentInboundReport    intent = "inbound_report"
	intentRunwayVacated    intent = "runway_vacated"
	intentGoingAround      intent = "going_around"
	intentCrossingRequest  intent = "crossing_request"
	intentReadback         intent = "readback"
	// intentFrequencyChange is the pilot asking to go to the next frequency,
	// which after landing is Ground (T24).
	intentFrequencyChange intent = "frequency_change_request"
	// intentOffProcedure is a pilot saying something clear that this seat has
	// no procedural act for — a remark, an observation, a question about
	// something other than what they hold, or information they are
	// volunteering. It is D49's act, and it exists because `unknown` catches
	// almost none of this: measured at Delivery and again at Ground, these
	// same transmissions came back as opening calls and got "go ahead".
	intentOffProcedure intent = "off_procedure"
	intentUnknown      intent = "unknown"
)

func (i intent) accepted() bool {
	return i.priority() > 0
}

// priority is the order Tower works the acts in one transmission. It is a
// controller rule, not a language judgement, so the model never gets to bury
// a go-around behind the readback or the pleasantry it happened to list first.
func (i intent) priority() int {
	switch i {
	case intentDistress:
		return 95
	case intentGoingAround:
		// An aircraft already climbing away from the runway: everything Tower
		// does next depends on it, and it is the one act here that is
		// happening rather than being asked for.
		return 90
	case intentUrgency:
		return 80
	case intentReadback:
		return 70
	case intentRunwayVacated:
		return 65
	case intentCrossingRequest:
		return 60
	case intentDepartureRequest:
		return 55
	case intentInboundReport:
		return 50
	case intentFrequencyChange:
		return 30
	case intentRadioCheck:
		return 20
	case intentOffProcedure:
		// Above contact and below every act that asks or answers. A pilot who
		// opens with who and where and then says something else has said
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

// gatherDesires gives an emergency what the rest of the call asked for.
//
// Over Pueblo DAL1561 said "Mayday, Mayday, Mayday, requesting direct KPUB,
// engine fire both engines". Center's judge filed the mayday as one act and the
// airport as another, only the first was read, and the pilot was asked their
// intentions (C101). Where a mayday is on final is part of the mayday.
// A value read back is not one asked for, so a readback's are left where they are.
func (h *hearing) gatherDesires() {
	if h.Act.Intent == intentDistress || h.Act.Intent == intentUrgency {
		h.Gather([]string{"runway", "position", "distance_nm", "request"}, intentInboundReport)
	}
}

type judgeContext struct {
	StateVersion uint64               `json:"state_version"`
	State        State                `json:"tower_state"`
	Flight       contract.FlightView  `json:"flight"`
	Station      contract.StationView `json:"station"`
	World        contract.WorldView   `json:"world"`
	Transcript   contract.Transcript  `json:"transcript"`
}

func (m *Module) judge(ctx context.Context, state State, stateVersion uint64, input contract.Input) (hearing, error) {
	// "Say again" for words the pilot never heard asks for them, and is
	// decided again (requestedAgain).
	if again, unheard := requestedAgain(state, input); unheard {
		return hearing{Act: again}, nil
	}
	// A call made by pressing one of this position's buttons is already
	// understood: the key names the act. One it no longer offers is judged by
	// its words, as a typed turn is.
	if act, ok := m.pressed(ctx, state, input); ok {
		return hearing{Act: act}, nil
	}
	if m.model == nil {
		return hearing{}, fmt.Errorf("tower: language model is not configured")
	}
	facts, err := json.Marshal(judgeContext{
		StateVersion: stateVersion, State: state, Flight: input.Flight,
		Station: input.Station, World: judgeWorld(input.World), Transcript: *input.Transcript,
	})
	if err != nil {
		return hearing{}, fmt.Errorf("tower: encode judge context: %w", err)
	}
	// The transmission again, on its own line and last, in the "Pilot:" form
	// the examples are written in. Inside the facts alone it was read as a
	// briefing: into Vancouver, "Standby AC21" came back "the actual pilot
	// transmission is missing from your prompt" and was answered "say again".
	// Departure found the same on three of four turns of a departure.
	spoken, err := json.Marshal(strings.TrimSpace(input.Transcript.Text))
	if err != nil {
		return hearing{}, fmt.Errorf("tower: encode transcript: %w", err)
	}
	prompt := `You are the language-judgement component inside an airport Tower controller.
Classify the pilot's meaning and extract the values they said. You do not issue, approve or
invent any takeoff clearance, landing clearance, runway or instruction. Never fill a slot with
a value the pilot did not say.

Return exactly one JSON object with this schema:
{"intent":"distress|urgency|radio_check|contact|departure_request|crossing_request|inbound_report|runway_vacated|frequency_change_request|going_around|readback|off_procedure|unknown","confidence":0.0,"slots":{},"also":[{"intent":"...","confidence":0.0}]}

Most transmissions are one act, and then omit "also" entirely. When the pilot clearly did
two separate things in one breath, put one in the top-level fields and name the rest in
"also", at most two. Entries in "also" carry an intent and confidence, and slots only when
the pilot actually said a value for one. Do not split one act into two, and never invent an
act to fill "also". A callsign attached to another act is not a separate contact, and a
readback is not also an acknowledgement. Tower decides which act it answers first after you
return them.

Intents:
- radio_check: the pilot asks for a radio or readability check.
- contact: an opening call that reports who and where they are without asking for anything yet.
  It is only ever who and where they are. The same call followed by a remark, an
  observation or anything else the pilot chose to say is off_procedure, not contact.
- departure_request: the pilot says they are ready for departure, ready to go, or holding
  short and ready.
- crossing_request: the pilot asks to cross a runway, or reports holding short of one and
  crossing it.
- inbound_report: the pilot reports an arrival position or asks to land, including a full
  stop, a touch and go, or the option. An arrival checking in on the approach ("ILS runway
  zero six left with you") is an inbound_report.
- runway_vacated: the pilot reports they are clear of, or off, the runway.
- frequency_change_request: the pilot asks to change to another frequency, usually Ground after
  landing — "request frequency change to ground", "can we go to ground".
- distress: the pilot is in grave and imminent danger. "Mayday" says so outright, and so do
  fire, smoke, an engine failure on takeoff or approach, or a total failure without the word.
- urgency: the pilot has a problem that is not yet grave. "Pan-Pan" says so outright, and so
  do minimum fuel, a sick passenger, or a manageable equipment failure.
- going_around: the pilot reports that they are going around or discontinuing the approach.
- readback: the pilot repeats a clearance or instruction they were just given, including a
  runway crossing ("cross runway one five left") and a hold short.
- off_procedure: the pilot says something clear that is none of the above — a remark, an
  observation, a question about something other than what they hold, or information they
  are volunteering about the flight. The words arrived perfectly well and there is simply
  no procedural act for them. Prefer this over unknown whenever you can tell what they said.
- unknown: anything else, or anything too ambiguous to place.

Slots, all optional strings, omitted when the pilot did not say them:
- "runway": the runway they named, as said: "07", "25L".
- "position": where they say they are: "holding short", "final", "left downwind", "ten miles north".
- "distance_nm": how far out they say they are, digits only: "5".
- "request": what an arrival wants, one of "full_stop", "touch_and_go", "option", "low_approach".
- "problem": what is wrong, in the pilot's own words, on a distress or urgency act.
Use {} when the pilot said none of them. Confidence must be between 0 and 1.

Examples:
Pilot: "miami tower, air canada two one, request frequency change to ground" -> {"intent":"frequency_change_request","confidence":0.93,"slots":{}}
Pilot: "cleared to land runway two seven, november one two three" -> {"intent":"readback","confidence":0.94,"slots":{"runway":"27"}}
Pilot: "tower, how do you read?" -> {"intent":"radio_check","confidence":0.94,"slots":{}}
Pilot: "ottawa tower, november one two three, holding short runway two five" -> {"intent":"contact","confidence":0.9,"slots":{"runway":"25","position":"holding short"}}
Pilot: "november one two three, holding short two five, ready for departure" -> {"intent":"departure_request","confidence":0.95,"slots":{"runway":"25","position":"holding short"}}
Pilot: "tower, november one two three, five mile final runway two five, full stop" -> {"intent":"inbound_report","confidence":0.95,"slots":{"runway":"25","position":"final","distance_nm":"5","request":"full_stop"}}
Pilot: "montreal tower, air canada twenty one, ILS zero six left with you" -> {"intent":"inbound_report","confidence":0.93,"slots":{"runway":"06L","position":"final"}}
Pilot: "left downwind for two five, request the option" -> {"intent":"inbound_report","confidence":0.92,"slots":{"runway":"25","position":"left downwind","request":"option"}}
Pilot: "we're clear of the runway at bravo" -> {"intent":"runway_vacated","confidence":0.93,"slots":{"position":"bravo"}}
Pilot: "mayday mayday mayday, november one two three, engine fire, five mile final runway two five" -> {"intent":"distress","confidence":0.98,"slots":{"problem":"engine fire","runway":"25","position":"final","distance_nm":"5"}}
Pilot: "pan pan pan pan, november one two three, sick passenger, request full stop" -> {"intent":"urgency","confidence":0.95,"slots":{"problem":"sick passenger","request":"full_stop"}}
Pilot: "november one two three is going around" -> {"intent":"going_around","confidence":0.95,"slots":{}}
Pilot: "runway two five cleared for takeoff, november one two three" -> {"intent":"readback","confidence":0.95,"slots":{"runway":"25"}}
Pilot: "toronto tower, air canada twenty one, holding short one five left, request crossing" -> {"intent":"crossing_request","confidence":0.94,"slots":{"runway":"15L","position":"holding short"}}
Pilot: "cross runway one five left, air canada twenty one" -> {"intent":"readback","confidence":0.95,"slots":{"runway":"15L"}}
Pilot: "clear of two five at bravo, can we go to ground" -> {"intent":"runway_vacated","confidence":0.92,"slots":{"runway":"25","position":"bravo"},"also":[{"intent":"frequency_change_request","confidence":0.9}]}
Pilot: "cleared to land two five, and we're going around, going around" -> {"intent":"readback","confidence":0.8,"slots":{"runway":"25"},"also":[{"intent":"going_around","confidence":0.95}]}
Pilot: "nice evening down there" -> {"intent":"unknown","confidence":0.96,"slots":{}}

Current controller facts:
` + string(facts) + `

That is the situation. The transmission to judge is the one line below, and it is
the only thing you are being asked about. Reply with the JSON object and nothing else.

Pilot: ` + string(spoken)

	response, err := m.model.Invoke(ctx, contract.ModelRequest{
		ID:   input.EventID + ":tower:judge:" + fmt.Sprint(stateVersion),
		Role: contract.RoleTower, Task: contract.ModelTaskJudge,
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
		return hearing{}, fmt.Errorf("tower: model judgement is not a JSON object")
	}
	heard, err := contract.ReadActs(object, actRules)
	if err != nil {
		return hearing{}, fmt.Errorf("tower: %w", err)
	}
	h := hearing{Heard: heard}
	h.gatherDesires()
	return h, nil
}

// actRules is how this seat reads a judgement. A broken tail behind a good
// first act is a thing this model server produces (Ground's G61): the first
// act is kept when it reads cleanly on its own, but never when what was broken
// might have been the go-around or an emergency.
var actRules = contract.ActRules[intent]{
	Accepted: intent.accepted, Priority: intent.priority, Unknown: intentUnknown,
	MinimumConfidence: minimumConfidence, MaxActs: maxActs,
	Salvage: true, NeverDropped: []intent{intentGoingAround, intentDistress, intentUrgency},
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
