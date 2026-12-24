package answer_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What a pilot told "unable" should be told to do instead, and the situation
// that decides it.
//
// The deterministic tests next door prove what this package does with a key;
// these are the evidence that the prompt can choose one. Several pairs share
// the words and differ only in the situation, because that is what the
// situation is for: "can we go now" at the gate is a taxi request and at the
// hold line is Tower's. The run against a real model is behind the `model` tag
// in explain_acceptance_test.go; this file is in the ordinary build so the
// cases are checked for shape on every gate.

// ExplainCorpusVersion changes when the cases do.
const ExplainCorpusVersion = "explain-corpus-2"

var (
	groundSteps = []answer.Option{
		{Key: "tower_handles_it", Detail: "takeoff, landing, lining up, and anything about using a runway are Tower's"},
		{Key: "delivery_handles_it", Detail: "the IFR clearance, its route, altitude and squawk are Delivery's"},
		{Key: "request_taxi", Detail: "no taxi has been issued; the pilot should ask Ground for taxi, with position and destination"},
		{Key: "nobody_has_it", Detail: "nothing at this console covers the request, and no other position has it either"},
	}
	groundTaxiingSteps = []answer.Option{
		{Key: "tower_handles_it", Detail: "takeoff, landing, lining up, and anything about using a runway are Tower's"},
		{Key: "delivery_handles_it", Detail: "the IFR clearance, its route, altitude and squawk are Delivery's"},
		{Key: "request_progressive_taxi", Detail: "taxi was issued; a pilot unsure of where to go can ask for progressive taxi"},
		{Key: "nobody_has_it", Detail: "nothing at this console covers the request, and no other position has it either"},
	}
	deliverySteps = []answer.Option{
		{Key: "ground_handles_it", Detail: "pushback, start-up, taxi and anything about moving on the airport are Ground's"},
		{Key: "tower_handles_it", Detail: "takeoff, landing and anything about using a runway are Tower's"},
		{Key: "nobody_has_it", Detail: "nothing at this console covers the request, and no other position has it either"},
	}
	centerSteps = []answer.Option{
		{Key: "request_level", Detail: "the pilot can ask this position for a different level"},
		{Key: "request_direct", Detail: "the pilot can ask this position to proceed direct to a fix"},
		{Key: "request_weather_deviation", Detail: "the pilot can ask this position to deviate left or right of course for weather"},
		{Key: "approach_handles_it", Detail: "the approach, the landing runway and arrival sequencing are Approach's, after handoff"},
		{Key: "nobody_has_it", Detail: "nothing at this console covers the request, and no other position has it either"},
	}

	atTheGate = &contract.AircraftState{LatitudeDeg: 43.68, LongitudeDeg: -79.61,
		AltitudeFtMSL: 569, OnGround: true, HeadingDeg: 240}
	atTheHoldLine = &contract.AircraftState{LatitudeDeg: 43.67, LongitudeDeg: -79.64,
		AltitudeFtMSL: 569, OnGround: true, HeadingDeg: 330}
	atCruise = &contract.AircraftState{LatitudeDeg: 41.2, LongitudeDeg: -95.1,
		AltitudeFtMSL: 36000, GroundspeedKts: 480, HeadingDeg: 255}
	filedToLAX = &contract.FlightPlan{Origin: "CYYZ", Destination: "KLAX",
		Route: "HABBS7 DUNKS J16 BAE ANJLL4", CruiseAltitudeFt: 36000, AircraftICAO: "B38M"}
)

// nextStep is one "unable" and the step it has to reach.
type nextStep struct {
	Name      string
	Role      contract.Role
	Options   []answer.Option
	Said      string
	Wanted    string
	Situation answer.Situation
	Want      string
	Why       string
}

var nextStepCorpus = []nextStep{
	{
		Name: "ready to go at the gate is a taxi request", Role: contract.RoleGround, Options: groundSteps,
		Said: "ground, AC21, we're all set, can we go now", Wanted: "to start moving for departure",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAX, Recent: []contract.Exchange{
			{Pilot: "delivery, AC21 IFR to Los Angeles", Controller: "AC21, cleared to KLAX as filed, squawk 4231", By: contract.RoleDelivery},
			{Pilot: "cleared to KLAX as filed, squawk 4231, AC21", Controller: "AC21, readback correct, contact Ground", By: contract.RoleDelivery},
		}},
		Want: "request_taxi",
		Why:  "nobody has given them taxi yet, so the next step is asking for it",
	},
	{
		Name: "ready to go at the hold line is Tower's", Role: contract.RoleGround, Options: groundTaxiingSteps,
		Said: "ground, AC21, we're all set, can we go now", Wanted: "a takeoff clearance",
		Situation: answer.Situation{Ownship: atTheHoldLine, Plan: filedToLAX, Recent: []contract.Exchange{
			{Pilot: "ground, AC21 ready to taxi", Controller: "AC21, taxi to runway 24 via A, hold short of runway 24", By: contract.RoleGround},
			{Pilot: "taxi 24 via A, hold short 24, AC21", Controller: "AC21, readback correct", By: contract.RoleGround},
		}},
		Want: "tower_handles_it",
		Why:  "the same words at the runway are a takeoff, and the takeoff is Tower's",
	},
	{
		Name: "a pushback asked of Delivery is Ground's", Role: contract.RoleDelivery, Options: deliverySteps,
		Said: "and can we get push and start from you as well", Wanted: "pushback approval",
		Situation: answer.Situation{Ownship: atTheGate, Plan: filedToLAX},
		Want:      "ground_handles_it",
		Why:       "pushback is the surface controller's",
	},
	{
		Name: "a shortcut at cruise is a direct request", Role: contract.RoleCenter, Options: centerSteps,
		Said: "center, AC21, any chance of a shortcut today", Wanted: "a shorter routing",
		Situation: answer.Situation{Ownship: atCruise, Plan: filedToLAX},
		Want:      "request_direct",
		Why:       "Center can give a direct; the pilot needs to name the fix",
	},
	{
		Name: "the landing runway at the destination is Approach's", Role: contract.RoleCenter, Options: centerSteps,
		Said: "center, AC21, which runway are they landing at Los Angeles", Wanted: "the arrival runway at KLAX",
		Situation: answer.Situation{Ownship: atCruise, Plan: filedToLAX},
		Want:      "approach_handles_it",
		Why:       "the landing runway is the arrival controller's",
	},
	{
		Name: "dinner plans are nobody's", Role: contract.RoleGround, Options: groundSteps,
		Said: "ground, AC21, any good places to eat near the field", Wanted: "restaurant recommendations",
		Situation: answer.Situation{Ownship: atTheGate},
		Want:      "nobody_has_it",
		Why:       "no position has it, and saying so is the honest step",
	},
	{
		Name: "weather with no observation is the destination's ATIS", Role: contract.RoleCenter,
		Options: append(append([]answer.Option{}, centerSteps[:4]...),
			answer.Option{Key: "destination_atis", Detail: "the weather and runway in use at CYOW, the destination, are broadcast on its ATIS, which the pilot can listen to"},
			centerSteps[4]),
		Said:   "TORONTO's sender requests weather information at Ottawa International Airport.",
		Wanted: "request for weather information at Ottawa International Airport",
		Situation: answer.Situation{Ownship: atCruise, Plan: &contract.FlightPlan{Origin: "KSEA", Destination: "CYOW",
			Route: "MONTN2 SEA DCT NORMY J12 EPH MEECH4", CruiseAltitudeFt: 39000, AircraftICAO: "A339"}},
		Want: "destination_atis",
		Why: "Toronto Center, 17 November: with no weather option the model chose nobody_has_it, " +
			"which was true of the options and not of the world. A request for weather at a " +
			"deviation option's side is still not a deviation.",
	},
}

// Every case has to want a key its own options offer.
func TestEveryNextStepCaseIsWellFormed(t *testing.T) {
	for _, this := range nextStepCorpus {
		offered := map[string]bool{}
		for _, option := range this.Options {
			offered[option.Key] = true
		}
		assert.True(t, offered[this.Want], "%s wants %q, which its options do not offer", this.Name, this.Want)
		assert.NotEmpty(t, this.Why, this.Name)
		_, err := answer.Explain(context.Background(), answer.ExplainRequest{
			Model: replies(`{"option":"x","confidence":0.9}`, nil), Role: this.Role,
			Options: this.Options, Said: this.Said, Wanted: this.Wanted,
			Situation: this.Situation, ID: "corpus",
		})
		require.NoError(t, err, this.Name)
	}
}
