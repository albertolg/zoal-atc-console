package answer

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The question after "unable".
//
// The answer can conclude that a pilot wanted something no fact on this
// position's sheet covers, and every role then said one fixed sentence:
// "unable, Ground has no information on that". It is true, and it leaves the
// pilot exactly where they were — they know what they cannot have and not what
// they can do. A real controller saying unable says why, and what to do
// instead: that is Tower's, ask for taxi first, say the level you want.
//
// So the role asks a second question of the same shape as the first. It offers
// an enumeration of what this position can tell a pilot to do next, each a key
// with a description, and the model returns which one fits. The words are the
// role's and every value in them is looked up by the role, so nothing the
// model wrote reaches a radio; a key is all that comes back, and a key
// authorizes nothing.
//
// Unlike the first question this one is asked with the situation in front of
// it — what the aircraft is doing, what it filed, and the last exchanges it
// had with this console — because "can we go now" means a takeoff at the hold
// line and a descent at cruise, and the transmission alone does not say which.

// ExplainPromptVersion changes whenever the explanation prompt does.
const ExplainPromptVersion = "explain-v1"

// explainConfidence is the gate. The same as the answer's, for the same
// reason: the worst a wrong key does is send the pilot to the wrong next step,
// in words that authorize nothing, and the floor below it is the sentence every
// role said before this existed.
const explainConfidence = 0.65

// explainDeadline bounds the explanation. It is decoded as a judgement and
// takes a second or two; a pilot who has been stood by through the answer's
// reasoning is not kept waiting past this for the reason.
const explainDeadline = 20 * time.Second

// recentExchanges is how many earlier exchanges the explanation is shown.
const recentExchanges = 3

// Option is one thing a position can tell a pilot to do instead, offered by
// key. Detail is what it means, for choosing, and is never spoken.
type Option struct {
	Key    string
	Detail string
}

// Situation is what the explanation is told about the flight beyond the
// transmission itself. Every part is optional: a lookup that failed costs
// context, never the answer.
type Situation struct {
	// Ownship is the aircraft's own telemetry, when the console has any. A
	// position at exactly 0,0 is none: ingestion rejects null island, so a
	// zero there is a record that was never filled rather than a place.
	Ownship *contract.AircraftState
	// Plan is what the pilot filed, when anything was.
	Plan *contract.FlightPlan
	// Recent is the last few exchanges before the one being explained, oldest
	// first.
	Recent []contract.Exchange
}

// Situate gathers the situation for a stood-by question. The exchange the
// question was asked in is left out: it is the transmission being explained,
// and showing it twice tells the model nothing.
func Situate(ctx context.Context, input contract.Input, asked Question,
	plans contract.FlightPlans, exchanges contract.Exchanges) Situation {

	var situation Situation
	if own := input.World.Ownship; own.LatitudeDeg != 0 || own.LongitudeDeg != 0 {
		situation.Ownship = &own
	}
	if plans != nil {
		if plan, found, err := plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			situation.Plan = &plan
		}
	}
	if exchanges != nil {
		recent, err := exchanges.Recent(ctx, input.Flight.ID, recentExchanges+1)
		if err == nil {
			situation.Recent = earlier(recent, asked.TurnID)
		}
	}
	return situation
}

// earlier is the recent exchanges without the one being explained, bounded.
func earlier(recent []contract.Exchange, turnID string) []contract.Exchange {
	var kept []contract.Exchange
	for _, exchange := range recent {
		if turnID != "" && exchange.TurnID == turnID {
			continue
		}
		kept = append(kept, exchange)
	}
	if len(kept) > recentExchanges {
		kept = kept[len(kept)-recentExchanges:]
	}
	return kept
}

// ExplainRequest is one explaining question.
type ExplainRequest struct {
	Model contract.LanguageModel
	Role  contract.Role
	// Options are what this position can tell the pilot to do, in the order the
	// role wants them offered.
	Options []Option
	// Said is the pilot's transmission, as the stood-by question kept it.
	Said string
	// Wanted is the answer's own description of what the pilot wanted. It is
	// the model's prose and is used only as context for this question.
	Wanted    string
	Situation Situation
	// ID is the request's stable identity, so a reclaimed turn reuses the
	// cached explanation.
	ID string
}

// Explanation is the option chosen, or none.
type Explanation struct {
	Key        string
	Confidence float64
}

// Explain asks which option fits. Like Ask it returns no error for anything
// the model did: a provider that failed, an answer that would not parse, one
// below the gate and one naming no offered key are all no explanation, and the
// role says what it said before this existed.
func Explain(ctx context.Context, request ExplainRequest) (Explanation, error) {
	if request.Model == nil {
		return Explanation{}, fmt.Errorf("answer: language model is not configured")
	}
	if strings.TrimSpace(request.Said) == "" {
		return Explanation{}, fmt.Errorf("answer: nothing was said to explain")
	}
	offered := map[string]Fact{}
	for _, option := range request.Options {
		key := strings.TrimSpace(option.Key)
		if key == "" {
			return Explanation{}, fmt.Errorf("answer: an option was offered with no key")
		}
		if _, already := offered[key]; already {
			return Explanation{}, fmt.Errorf("answer: option %q was offered twice", key)
		}
		offered[key] = Fact{Key: key, Detail: strings.TrimSpace(option.Detail)}
	}
	if len(offered) == 0 {
		return Explanation{}, fmt.Errorf("answer: no options were offered to explain with")
	}
	response, err := request.Model.Invoke(ctx, contract.ModelRequest{
		ID: request.ID, Role: request.Role, Task: contract.ModelTaskExplain,
		PromptVersion: ExplainPromptVersion,
		Prompt:        composeExplanation(request),
		Transcript:    request.Said,
	})
	if err != nil {
		return Explanation{}, nil
	}
	return parseExplanation(response.Text, offered), nil
}

// choice is the model's JSON for the explanation.
type choice struct {
	Option     string  `json:"option"`
	Confidence float64 `json:"confidence"`
}

func parseExplanation(text string, offered map[string]Fact) Explanation {
	said, found := lastOf[choice](text)
	if !found || said.Confidence < explainConfidence || said.Confidence > 1 {
		return Explanation{Confidence: said.Confidence}
	}
	key, ok := match(said.Option, offered)
	if !ok {
		return Explanation{Confidence: said.Confidence}
	}
	return Explanation{Key: key, Confidence: said.Confidence}
}

// composeExplanation writes the prompt. Everything variable goes in as JSON, so
// a transcript or an earlier transmission cannot close a quote and answer for
// the envelope.
func composeExplanation(request ExplainRequest) string {
	options := make([]map[string]string, 0, len(request.Options))
	for _, option := range request.Options {
		entry := map[string]string{"key": strings.TrimSpace(option.Key)}
		if detail := strings.TrimSpace(option.Detail); detail != "" {
			entry["means"] = detail
		}
		options = append(options, entry)
	}
	document := map[string]any{
		"position":         string(request.Role),
		"options":          options,
		"pilot_said":       strings.TrimSpace(request.Said),
		"recent_exchanges": exchanges(request.Situation.Recent),
	}
	if own := request.Situation.Ownship; own != nil {
		document["aircraft"] = aircraft(*own)
	}
	if wanted := strings.TrimSpace(request.Wanted); wanted != "" {
		document["what_they_wanted"] = wanted
	}
	if plan := request.Situation.Plan; plan != nil {
		document["flight_plan"] = filed(*plan)
	}
	// Maps of strings, numbers and booleans cannot fail to marshal.
	encoded, _ := json.Marshal(document)
	return explainInstructions + "\n" + string(encoded)
}

// aircraft is the telemetry worth reasoning over, rounded so one prompt is not
// a different prompt every tick for a number nobody needs to the foot.
func aircraft(own contract.AircraftState) map[string]any {
	state := map[string]any{
		"on_ground":       own.OnGround,
		"altitude_ft_msl": math.Round(own.AltitudeFtMSL/100) * 100,
		"groundspeed_kts": math.Round(own.GroundspeedKts),
		"heading_deg":     math.Round(own.HeadingDeg),
		"latitude_deg":    math.Round(own.LatitudeDeg*100) / 100,
		"longitude_deg":   math.Round(own.LongitudeDeg*100) / 100,
	}
	if own.IndicatedAirspeedKts > 0 {
		state["indicated_airspeed_kts"] = math.Round(own.IndicatedAirspeedKts)
	}
	if own.SquawkCode > 0 {
		state["squawk"] = fmt.Sprintf("%04d", own.SquawkCode)
	}
	if strings.TrimSpace(own.AircraftType) != "" {
		state["type"] = own.AircraftType
	}
	return state
}

func filed(plan contract.FlightPlan) map[string]any {
	out := map[string]any{}
	set := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			out[key] = value
		}
	}
	set("origin", plan.Origin)
	set("destination", plan.Destination)
	set("route", plan.Route)
	set("type", plan.AircraftICAO)
	if plan.CruiseAltitudeFt > 0 {
		out["cruise_altitude_ft"] = plan.CruiseAltitudeFt
	}
	return out
}

func exchanges(recent []contract.Exchange) []map[string]string {
	out := make([]map[string]string, 0, len(recent))
	for _, exchange := range recent {
		entry := map[string]string{}
		if pilot := strings.TrimSpace(exchange.Pilot); pilot != "" {
			entry["pilot"] = pilot
		}
		if said := strings.TrimSpace(exchange.Controller); said != "" {
			entry["atc"] = said
		}
		if exchange.By != "" {
			entry["by"] = string(exchange.By)
		}
		if len(entry) > 0 {
			out = append(out, entry)
		}
	}
	return out
}

// explainInstructions is the whole of the explaining question. Like the
// answer's, it names no position and no option: those arrive per call.
const explainInstructions = `You are a component inside an air traffic control position. A pilot asked for something
this position cannot give or report, and the position is about to tell them "unable". Your
job is to choose what the position should tell the pilot to do instead, from the options it
offers, so the pilot knows their next step.

You are given the position's options, each with a key and what it means, the pilot's
transmission, a short description of what they wanted, the aircraft's current state, its filed
flight plan when there is one, and the last few exchanges this flight had with air traffic
control, oldest first. Return exactly one JSON object with this schema and nothing else:
{"option":"key","confidence":0.0}

Rules:
- "option" is exactly one key from the options you were given, copied exactly. Never invent a
  key and never write the words the controller should say.
- Use the aircraft state and the recent exchanges to place the request in the flight. An
  aircraft on the ground asking to "go" wants a different next step from one at cruise.
- Prefer an option that tells the pilot who handles the request, or what request to make
  instead, over an option that only says nobody has it. Choose that one only when nothing else
  fits.
- "confidence" is between 0 and 1 and is about whether the option fits what the pilot wanted.

The options, the transmission and the situation follow as JSON.`
