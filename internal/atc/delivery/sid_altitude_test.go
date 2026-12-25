package delivery_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// keptaLike is a Toronto vector departure with the shape the file gives it: a
// climb on runway heading to a thousand feet, vectors, and a transition that
// publishes a limit at its fix.
func keptaLike(limitRule string, limitFt int, after ...contract.ProcedureLeg) contract.Procedure {
	procedure := vectored("KEPTA3", []string{"05"}, []string{"WOZEE"})
	procedure.Segments = []contract.ProcedureSegment{
		{Kind: contract.SegmentRunway, Transition: "RW05", Runways: []string{"05"}, Legs: []contract.ProcedureLeg{
			// A VA prints its altitude with no rule, which decodes as "at". It is
			// where the climb on runway heading ends, not a limit on the climb.
			{Path: "VA", CourseDeg: 57, AltitudeFt: 1000, AltitudeRule: "@"},
			{Path: "VM", CourseDeg: 57},
		}},
		{Kind: contract.SegmentEnroute, Transition: "WOZEE", Legs: append([]contract.ProcedureLeg{
			{Fix: "KEPTA", Path: "IF"},
			{Fix: "WOZEE", Path: "TF", AltitudeFt: limitFt, AltitudeRule: limitRule},
		}, after...)},
	}
	return procedure
}

// An aircraft cannot be cleared above an "at or below" the assigned SID
// publishes.
func TestTheInitialClimbStopsWhereTheDepartureProcedurePublishesALimit(t *testing.T) {
	text, clearance := clearedOut(t, "05", []contract.Procedure{keptaLike("-", 9000)},
		contract.FlightPlan{Destination: "CYUL", Route: "KEPTA3 WOZEE J500 CYUL"})

	assert.Equal(t, "KEPTA3", clearance.Departure)
	assert.Equal(t, 9000, clearance.InitialFt)
	assert.Equal(t, "published_by_the_departure_procedure", clearance.InitialFrom)
	assert.Contains(t, text, "climb and maintain niner thousand")
	assert.Contains(t, text, "expect flight level two niner zero")
}

// An "at" restriction at a fix is a limit as much as an "at or below" is.
func TestAnAtRestrictionAtAFixIsWhereTheProcedureStops(t *testing.T) {
	_, clearance := clearedOut(t, "05", []contract.Procedure{keptaLike("@", 7000)},
		contract.FlightPlan{Destination: "CYUL", Route: "KEPTA3 WOZEE J500 CYUL"})

	assert.Equal(t, 7000, clearance.InitialFt)
}

// When a later fix publishes a floor above an earlier limit, the procedure
// climbs past that limit, so it does not stop the initial climb.
func TestALimitThatTheProcedureClimbsPastIsNotAStopAltitude(t *testing.T) {
	text, clearance := clearedOut(t, "05", []contract.Procedure{keptaLike("-", 9000,
		contract.ProcedureLeg{Fix: "DERLO", Path: "TF", AltitudeFt: 11000, AltitudeRule: "+"})},
		contract.FlightPlan{Destination: "CYUL", Route: "KEPTA3 WOZEE J500 CYUL"})

	assert.Zero(t, clearance.InitialFt)
	assert.Contains(t, text, "climb and maintain flight level two niner zero")
}

// A departure that publishes only a climb to an altitude and then vectors, such
// as Ottawa's CYOW4, has no limit to read.
func TestAClimbToAnAltitudeIsNotALimit(t *testing.T) {
	procedure := vectored("CYOW4", []string{"05"}, nil)
	procedure.Segments = []contract.ProcedureSegment{
		{Kind: contract.SegmentRunway, Transition: "RW05", Runways: []string{"05"}, Legs: []contract.ProcedureLeg{
			{Path: "VA", CourseDeg: 70, AltitudeFt: 1000, AltitudeRule: "@"},
			{Path: "VM", CourseDeg: 70},
		}},
	}
	text, clearance := clearedOut(t, "05", []contract.Procedure{procedure}, contract.FlightPlan{})

	assert.Zero(t, clearance.InitialFt)
	assert.Contains(t, text, "climb and maintain flight level two niner zero")
}

// The lower of the two limits wins. FL220 is above the top of the terminal
// area, so the airspace decides.
func TestTheAirspaceStillBoundsAProcedureThatPublishesAHigherLimit(t *testing.T) {
	fields, inUse := departing(t, "05", []contract.Procedure{keptaLike("-", 22000)})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: stations(), Field: inUse, Airspace: ottawaAirspace(),
		Plans: filed(contract.FlightPlan{Destination: "CYUL", Route: "KEPTA3 WOZEE J500 CYUL"}),
	})
	text, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYUL, flight level two niner zero")

	assert.Equal(t, 12000, clearance.InitialFt)
	assert.Equal(t, "bounded_by_this_facility_airspace", clearance.InitialFrom)
	assert.Contains(t, text, "climb and maintain one two thousand")
}
