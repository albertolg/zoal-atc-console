package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Most pilots in a simulator have not filed anything, and a controller has to
// work them anyway. So "the plan says nothing" has to be answerable without a
// plan to look at, and has to be the whole of the question: a plan with one
// field filled is a plan, however little it says.
func TestAPlanThatSaysNothingIsTheOnlyPlanThatSaysNothing(t *testing.T) {
	var nothing contract.FlightPlan
	assert.True(t, nothing.IsZero())

	// Each field on its own makes it a plan.
	for _, test := range []struct {
		name  string
		plan  contract.FlightPlan
		isOne bool
	}{
		{"a callsign", contract.FlightPlan{Callsign: "AC21"}, false},
		{"a destination", contract.FlightPlan{Destination: "CYYZ"}, false},
		{"an origin", contract.FlightPlan{Origin: "CYUL"}, false},
		{"a cruise altitude", contract.FlightPlan{CruiseAltitudeFt: 34000}, false},
		{"an aircraft type", contract.FlightPlan{AircraftICAO: "B738"}, false},
		{"a route", contract.FlightPlan{Route: "GOPUP4 HOCKE"}, false},
		{"the runways the plan was made for", contract.FlightPlan{DepartureRunway: "06L"}, false},
		{"a fix on the route", contract.FlightPlan{Fixes: []contract.Fix{{Ident: "HOCKE"}}}, false},
		{
			// A cruise altitude of zero is not a plan: it is a field nobody
			// filled, and treating it as one would send an aircraft to sea
			// level.
			name:  "a cruise altitude of zero",
			plan:  contract.FlightPlan{CruiseAltitudeFt: 0},
			isOne: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.isOne, test.plan.IsZero())
		})
	}
}
