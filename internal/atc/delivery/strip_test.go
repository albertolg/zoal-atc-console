package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// How a clearance states its limit and route, and the record of where each
// element came from.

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

// 4-2-1 b.1 and 4-3-2 b.1(a). The word "airport" separates an airport limit
// from a NAVAID or a waypoint of the same name.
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

// "As filed" is said only when a filed route was read. 4-3-3 allows the
// abbreviated form when the filed route is unchanged and the facilities
// concerned have it.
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

// A plan filed from another field is an earlier leg or another flight's, so its
// route is not used.
func TestAPlanFiledFromAnotherFieldIsNotThisDeparture(t *testing.T) {
	text, clearance := clearingFrom(t, "CYOW", contract.FlightPlan{
		Origin: "CYUL", Destination: "CYYZ", Route: "DCT SOMEWHERE ELSE",
	})

	assert.NotContains(t, text, "as filed")
	assert.Empty(t, clearance.Route)
	assert.Equal(t, "filed_from_CYUL", clearance.RouteNone)
}

// Many simulator plans name no origin, and those are still used.
func TestAPlanWithNoOriginIsStillUsed(t *testing.T) {
	text, clearance := clearingFrom(t, "CYOW", contract.FlightPlan{
		Destination: "CYYZ", Route: "DCT PLYMH V300 KEDAK",
	})

	assert.Contains(t, text, "as filed")
	assert.Equal(t, "DCT PLYMH V300 KEDAK", clearance.Route)
}

// The clearance records the source of each element separately, because a
// correction or an amendment has to know which one it is changing.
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

// A VFR departure has no clearance limit, so nothing is said about a route.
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
