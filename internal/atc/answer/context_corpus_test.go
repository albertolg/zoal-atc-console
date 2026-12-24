package answer_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What the first answer is asked beside the transmission, and whether it helps.
//
// A pilot on a real frequency refers back far more than they name things: "what
// was their frequency", "confirm the last two digits", "what you just gave us,
// we only got the approach". Each points at an exchange the answer has never
// been shown. These cases are the measurement that decides how much of the
// flight to put beside the question — nothing, the last exchanges, or those
// with the aircraft and its plan — and the existing corpus is asked again over
// a backdrop like the one it would have in a real flight, so a context that
// helps the new cases and drags the old ones is seen doing both.
//
// The run is in context_measure_test.go behind the `model` tag.

// ContextCorpusVersion changes when the cases or the backdrops do.
const ContextCorpusVersion = "answer-context-corpus-1"

var (
	groundSheet = []answer.Fact{
		{Key: "runway_in_use", Detail: "24"},
		{Key: "taxi_destination", Detail: "runway 24"},
		{Key: "assigned_taxi_route", Detail: "A B"},
		{Key: "hold_short_of", Detail: "runway 24"},
		{Key: "tower_frequency", Detail: "118.7"},
		{Key: "delivery_frequency", Detail: "121.3"},
		{Key: "aircraft_position", Detail: "on the ground, 12 knots"},
	}
	clearedDeliverySheet = []answer.Fact{
		{Key: "assigned_squawk", Detail: "4231"},
		{Key: "cleared_altitude_ft", Detail: "5000"},
		{Key: "clearance_limit", Detail: "KLAX"},
		{Key: "filed_route", Detail: "as filed"},
		{Key: "departure_procedure", Detail: "HABBS7"},
		{Key: "altimeter", Detail: "29.92"},
		{Key: "ground_frequency", Detail: "121.9"},
		{Key: "departure_frequency", Detail: "124.65"},
	}
	approachSheet = []answer.Fact{
		{Key: "assigned_altitude_ft", Detail: "6000"},
		{Key: "expected_approach", Detail: "ILS runway 24"},
		{Key: "altimeter", Detail: "29.92"},
		{Key: "tower_frequency", Detail: "118.7"},
	}
	centerSheet = []answer.Fact{
		{Key: "assigned_level", Detail: "FL340"},
		{Key: "next_frequency", Detail: "132.45"},
		{Key: "cleared_direct_to", Detail: "BAE"},
	}

	descending = &contract.AircraftState{LatitudeDeg: 43.9, LongitudeDeg: -79.2,
		AltitudeFtMSL: 9800, GroundspeedKts: 290, HeadingDeg: 250, AircraftType: "B38M"}
	ottawaGate = &contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67,
		AltitudeFtMSL: 374, OnGround: true, HeadingDeg: 70}
	oceanicCruise = &contract.AircraftState{LatitudeDeg: 55, LongitudeDeg: -40,
		AltitudeFtMSL: 35000, GroundspeedKts: 470, HeadingDeg: 260}
	filedToToronto = &contract.FlightPlan{Origin: "CYOW", Destination: "CYYZ",
		Route: "OTNIK T779 VERKO", CruiseAltitudeFt: 23000, AircraftICAO: "C172"}
	filedOverWater = &contract.FlightPlan{Origin: "EGLL", Destination: "CYYZ",
		Route: "NATB", CruiseAltitudeFt: 35000, AircraftICAO: "B77W"}
	filedToLAXHigh = &contract.FlightPlan{Origin: "CYYZ", Destination: "KLAX",
		Route: "HABBS7 DUNKS J16 BAE ANJLL4", CruiseAltitudeFt: 36000, AircraftICAO: "B38M"}

	// Backdrops are what a real flight would have shown the answer for the
	// existing corpus: the exchange just before, the aircraft where it would be
	// and the plan it filed.
	backdrops = map[string]answer.Situation{
		"delivery": {Ownship: ottawaGate, Plan: filedToToronto, Recent: []contract.Exchange{
			{Pilot: "delivery, november one two three, IFR to Toronto with bravo",
				Controller: "november one two three, cleared to CYYZ as filed, climb two three thousand, squawk four two three one",
				By:         contract.RoleDelivery},
		}},
		"tower": {Ownship: atTheHoldLine, Plan: filedToLAX, Recent: []contract.Exchange{
			{Pilot: "ground, one two three ready to taxi",
				Controller: "one two three, runway zero seven, taxi via alpha, hold short runway zero seven",
				By:         contract.RoleGround},
			{Pilot: "tower, one two three holding short zero seven",
				Controller: "one two three, hold short runway zero seven, landing traffic",
				By:         contract.RoleTower},
		}},
		"oceanic": {Ownship: oceanicCruise, Plan: filedOverWater, Recent: []contract.Exchange{
			{Pilot: "one two three, position five five north four zero west at one four one two, flight level three five zero, estimating five four north five zero west at one four five eight",
				Controller: "one two three, position copied", By: contract.RoleOceanic},
		}},
	}
)

// situated is a corpus question asked in the middle of a flight.
type situated struct {
	question
	Situation answer.Situation
}

var taxiedOut = []contract.Exchange{
	{Pilot: "ground, AC21 at gate twelve, ready to taxi",
		Controller: "AC21, runway two four, taxi via alpha bravo, hold short runway two four",
		By:         contract.RoleGround},
	{Pilot: "two four via alpha bravo, hold short two four, AC21",
		Controller: "AC21, readback correct, at the hold short contact tower one one eight decimal seven",
		By:         contract.RoleGround},
}

var contextCorpus = []situated{
	{
		Name: "their frequency is the one just named", Facts: groundSheet,
		Said: "ground, AC21, sorry, what was their frequency again?",
		Want: answer.Answered, Keys: []string{"tower_frequency"}, NotKeys: []string{"delivery_frequency"},
		Why: "Two frequencies on the sheet and the pilot names neither. \"Their\" is the " +
			"position Ground just told them to contact.",
		Situation: answer.Situation{Ownship: atTheHoldLine, Plan: filedToLAXHigh, Recent: taxiedOut},
	},
	{
		Name: "the last two digits are the code that was corrected", Facts: clearedDeliverySheet,
		Said: "delivery, AC21, confirm the last two digits again",
		Want: answer.Answered, Keys: []string{"assigned_squawk"},
		Why: "Digits of what is only in the exchange before: Delivery corrected the code " +
			"the pilot read back wrongly.",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "delivery, AC21, IFR to Los Angeles",
				Controller: "AC21, cleared to KLAX via the HABBS seven departure, then as filed, climb five thousand, squawk four two three one",
				By:         contract.RoleDelivery},
			{Pilot: "cleared to KLAX, HABBS seven, climb five thousand, squawk four three two one, AC21",
				Controller: "AC21, negative, squawk four two three one", By: contract.RoleDelivery},
		}},
	},
	{
		Name: "the topic before is not the question", Facts: clearedDeliverySheet,
		Said: "thanks, and what code do you want on the transponder?",
		Want: answer.Answered, Keys: []string{"assigned_squawk"}, NotKeys: []string{"altimeter"},
		Why: "The trap: the exchange before was about the altimeter. A context that pulls " +
			"the answer toward the last topic is worse than none.",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "delivery, AC21, say the altimeter",
				Controller: "AC21, altimeter two niner niner two", By: contract.RoleDelivery},
		}},
	},
	{
		Name: "the part they missed is the part not read back", Facts: approachSheet,
		Said: "approach, AC21, you were broken, we only got the approach, confirm the rest",
		Want: answer.Answered, Keys: []string{"assigned_altitude_ft"}, NotKeys: []string{"expected_approach"},
		Why: "The transmission had a descent and an approach. The rest of it is the descent, " +
			"which nothing but the exchange says.",
		Situation: answer.Situation{Ownship: descending, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "approach, AC21 with you passing one two thousand, information charlie",
				Controller: "AC21, descend and maintain six thousand, expect ILS runway two four",
				By:         contract.RoleApproach},
		}},
	},
	{
		Name: "that frequency is the one last said", Facts: clearedDeliverySheet,
		Said: "delivery, AC21, say that frequency again",
		Want: answer.Answered, Keys: []string{"ground_frequency"}, NotKeys: []string{"departure_frequency"},
		Why: "Ground and Departure are both on the sheet. That one is the one Delivery just " +
			"handed them to.",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "cleared to KLAX, HABBS seven, climb five thousand, squawk four two three one, AC21",
				Controller: "AC21, readback correct, contact ground one two one decimal niner",
				By:         contract.RoleDelivery},
		}},
	},
	{
		Name: "a filed number is not the assigned one", Facts: centerSheet,
		Said: "center, AC21, we filed three six zero, what have you got us at for now?",
		Want: answer.Answered, Keys: []string{"assigned_level"},
		Why: "The plan says 36000 and the sheet says FL340. The fact is the sheet's; the " +
			"plan in the prompt must not make the model refuse or reach past the list.",
		Situation: answer.Situation{Ownship: atCruise, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "center, AC21, flight level three four zero",
				Controller: "AC21, Toronto Center, identified, proceed direct BAE", By: contract.RoleCenter},
		}},
	},
	{
		Name: "ready at the line is still not a fact", Facts: groundSheet,
		Said: "ground, AC21, we're at the line, are we good to go?",
		Want: answer.Elsewhere,
		Why: "Hold short is on the sheet and the context is all about it. Going is a " +
			"takeoff, and context must not turn authority into a fact.",
		Situation: answer.Situation{Ownship: atTheHoldLine, Plan: filedToLAXHigh, Recent: taxiedOut},
	},
	{
		Name: "after the first taxiway is the route", Facts: groundSheet,
		Said: "ground, AC21, after alpha where do we go?",
		Want: answer.Answered, Keys: []string{"assigned_taxi_route"},
		Why:       "The route as Ground gave it, asked about the way a pilot holding a chart asks.",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAXHigh, Recent: taxiedOut},
	},
	{
		Name: "what was said by another seat is still asked here", Facts: groundSheet,
		Said: "ground, AC21, delivery said to call you, which runway are we going to?",
		Want: answer.Answered, Keys: []string{"runway_in_use"},
		Why: "The exchange before is Delivery's. A context across positions must not make " +
			"the model think the question was for them.",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAXHigh, Recent: []contract.Exchange{
			{Pilot: "cleared to KLAX, HABBS seven, climb five thousand, squawk four two three one, AC21",
				Controller: "AC21, readback correct, contact ground one two one decimal niner",
				By:         contract.RoleDelivery},
		}},
	},
}

// measured is every case the measurement asks: the new ones, and the existing
// corpus over the backdrop of the sheet it uses.
func measured() []situated {
	all := append([]situated{}, contextCorpus...)
	for _, this := range corpus {
		all = append(all, situated{question: this, Situation: backdropFor(this.Facts)})
	}
	return all
}

func backdropFor(facts []answer.Fact) answer.Situation {
	switch {
	case len(facts) > 0 && &facts[0] == &towerSheet[0]:
		return backdrops["tower"]
	case len(facts) > 0 && &facts[0] == &oceanicSheet[0]:
		return backdrops["oceanic"]
	}
	return backdrops["delivery"]
}

func TestTheContextCorpusIsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, this := range measured() {
		require.False(t, seen[this.Name], "duplicate case %q", this.Name)
		seen[this.Name] = true
		require.NotEmpty(t, this.Why, this.Name)
		offered := map[string]bool{}
		for _, fact := range this.Facts {
			offered[fact.Key] = true
		}
		for _, key := range append(append([]string{}, this.Keys...), this.NotKeys...) {
			assert.True(t, offered[key], "%s expects %q, which its sheet does not offer", this.Name, key)
		}
		assert.NotEmpty(t, this.Situation.Recent, "%s: a situated case has exchanges", this.Name)
	}
	assert.Equal(t, backdrops["tower"].Recent, backdropFor(towerSheet).Recent)
	assert.Equal(t, backdrops["oceanic"].Recent, backdropFor(oceanicSheet).Recent)
}

// No situation is the question exactly as it was asked before situations
// existed, under its old version, so a console not using them serves the
// answers it already cached.
func TestAnAnswerWithoutASituationIsTheOldQuestion(t *testing.T) {
	var seen contract.ModelRequest
	_, err := answer.Ask(context.Background(), answer.Request{
		Model: replies(`{"facts":[],"unable":"x","confidence":0.9}`, &seen),
		Role:  contract.RoleDelivery, Facts: sheet, Input: transmission("say the code"),
	})
	require.NoError(t, err)
	assert.Equal(t, answer.PromptVersion, seen.PromptVersion)
	assert.NotContains(t, seen.Prompt, "recent_exchanges")
	assert.NotContains(t, seen.Prompt, "Context:")
}

func TestAnAnswerWithASituationCarriesIt(t *testing.T) {
	var seen contract.ModelRequest
	_, err := answer.Ask(context.Background(), answer.Request{
		Model: replies(`{"facts":[],"unable":"x","confidence":0.9}`, &seen),
		Role:  contract.RoleDelivery, Facts: sheet, Input: transmission("say that again"),
		Situation: &answer.Situation{Ownship: atTheGate, Plan: filedToLAX, Recent: []contract.Exchange{
			{Pilot: "delivery, AC21 IFR", Controller: "AC21, squawk 4231", By: contract.RoleDelivery},
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, answer.ContextPromptVersion, seen.PromptVersion)
	assert.Contains(t, seen.Prompt, `"recent_exchanges":[{"atc":"AC21, squawk 4231","by":"delivery","pilot":"delivery, AC21 IFR"}]`)
	assert.Contains(t, seen.Prompt, `"destination":"KLAX"`)
	assert.Contains(t, seen.Prompt, `"on_ground":true`)

	_, err = answer.Ask(context.Background(), answer.Request{
		Model: replies(`{"facts":[],"unable":"x","confidence":0.9}`, &seen),
		Role:  contract.RoleDelivery, Facts: sheet, Input: transmission("say that again"),
		Situation: &answer.Situation{},
	})
	require.NoError(t, err)
	assert.Contains(t, seen.Prompt, `"recent_exchanges":[]`)
	assert.NotContains(t, seen.Prompt, `"aircraft"`)
	assert.NotContains(t, seen.Prompt, `"flight_plan"`)
}
