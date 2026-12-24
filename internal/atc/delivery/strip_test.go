package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// What a clearance says it is, and what it can still say afterwards.
//
// "Cleared as filed" is real phraseology for deferring to a route both parties
// already have. It was said whether or not this console had ever seen one, and
// the clearance recorded "something came off the strip" as a single boolean
// covering two different facts.

func clearingFrom(t *testing.T, facility string, plan contract.FlightPlan) (string, delivery.Clearance) {
	t.Helper()
	plans := nothingFiled()
	if !plan.IsZero() {
		plans = filed(plan)
	}
	h := working(t, facility, facility+"_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: plans,
	})
	return issuedClearance(t, h, "delivery, test one two three, IFR to CYYZ, flight level two three zero")
}

// 4-2-1 b.1 and 4-3-2 b.1(a). The word is what separates an airport limit from
// a NAVAID or a waypoint of the same name, and a pilot flies towards whichever
// they heard.
func TestTheClearanceLimitIsSaidWithTheWordAirport(t *testing.T) {
	text, _ := clearingFrom(t, "CYOW", contract.FlightPlan{})
	assert.Contains(t, text, "cleared to Toronto Lester B Pearson Intl airport")
}

// A field the dataset has no name for is still an airport.
func TestASpelledLimitIsStillSaidWithTheWordAirport(t *testing.T) {
	unnamed := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		if icao == "CYOW" {
			return contract.Airport{ICAO: "CYOW", Name: "Ottawa Macdonald-Cartier Intl"}, true, nil
		}
		return contract.Airport{ICAO: "CYYZ"}, true, nil
	})
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYYZ", "altitude_ft": "23000"}),
		Airports: unnamed, Stations: stations(), Plans: nothingFiled(),
	})

	text, _ := issuedClearance(t, h, "IFR to CYYZ, flight level two three zero")
	assert.Contains(t, text, "cleared to Charlie Yankee Yankee Zulu airport")
}

// Said only when a route was actually read. 4-3-3 allows the abbreviated form
// when the filed route is unchanged and the facilities concerned have it;
// with nothing filed neither holds.
func TestAsFiledIsSaidOnlyWhenSomethingWasFiled(t *testing.T) {
	text, clearance := clearingFrom(t, "CYOW", contract.FlightPlan{})
	assert.NotContains(t, text, "as filed")
	assert.Empty(t, clearance.Route)
	assert.Equal(t, "nothing_filed", clearance.RouteNone)

	text, clearance = clearingFrom(t, "CYOW", contract.FlightPlan{
		Origin: "CYOW", Destination: "CYYZ", Route: "DCT PLYMH V300 KEDAK",
	})
	assert.Contains(t, text, "as filed")
	assert.Equal(t, "DCT PLYMH V300 KEDAK", clearance.Route,
		"the route that was cleared has to survive the plan being refetched")
	assert.Empty(t, clearance.RouteNone)
}

// A plan filed from somewhere else is either somebody else's or an earlier leg,
// and either way its route is not the route out of here.
func TestAPlanFiledFromAnotherFieldIsNotThisDeparture(t *testing.T) {
	text, clearance := clearingFrom(t, "CYOW", contract.FlightPlan{
		Origin: "CYUL", Destination: "CYYZ", Route: "DCT SOMEWHERE ELSE",
	})

	assert.NotContains(t, text, "as filed")
	assert.Empty(t, clearance.Route)
	assert.Equal(t, "filed_from_CYUL", clearance.RouteNone)
}

// A plan that names no origin is not evidence of anything, and refusing those
// would refuse most of what a simulator files.
func TestAPlanWithNoOriginIsStillUsed(t *testing.T) {
	text, clearance := clearingFrom(t, "CYOW", contract.FlightPlan{
		Destination: "CYYZ", Route: "DCT PLYMH V300 KEDAK",
	})

	assert.Contains(t, text, "as filed")
	assert.Equal(t, "DCT PLYMH V300 KEDAK", clearance.Route)
}

// One boolean used to answer "did the pilot say this" for two different facts.
// A correction or an amendment has to know which of them it is changing.
func TestEachElementRecordsWhereItCameFrom(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("clearance_request", 0.95, map[string]string{"altitude_ft": "23000"}),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{
			Origin: "CYOW", Destination: "CYYZ", Route: "DCT PLYMH",
		}),
	})

	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR, flight level two three zero")
	assert.Equal(t, delivery.SourceFiled, clearance.DestinationFrom,
		"the limit came off the strip")
	assert.Equal(t, delivery.SourceSpoken, clearance.AltitudeFrom,
		"the level came out of the pilot's mouth")
}

// A VFR departure is cleared to nowhere, so it defers to no route either.
func TestAVFRDepartureSaysNothingAboutARoute(t *testing.T) {
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    judging("vfr_request", 0.95, nil),
		Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Plans: nothingFiled(),
	})

	text, _ := issuedClearance(t, h, "VFR to the north, request squawk")
	assert.NotContains(t, text, "as filed")
	assert.NotContains(t, text, "airport")
}
