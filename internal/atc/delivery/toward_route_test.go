package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// LaGuardia's fixes where the file puts them.
var laguardiaFixes = map[string]contract.Fix{
	"KIWIE": {Ident: "KIWIE", LatitudeDeg: 40.712783, LongitudeDeg: -73.825903},
	"VOBOZ": {Ident: "VOBOZ", LatitudeDeg: 40.668717, LongitudeDeg: -73.892811},
	"GLDMN": {Ident: "GLDMN", LatitudeDeg: 40.703469, LongitudeDeg: -73.969983},
	"NTHNS": {Ident: "NTHNS", LatitudeDeg: 40.671744, LongitudeDeg: -73.836958},
	"CNRSE": {Ident: "CNRSE", LatitudeDeg: 40.622425, LongitudeDeg: -73.886914},
	"ASALT": {Ident: "ASALT", LatitudeDeg: 40.527589, LongitudeDeg: -73.963939},
	"JUTES": {Ident: "JUTES", LatitudeDeg: 40.800083, LongitudeDeg: -73.757194},
	"TNNIS": {Ident: "TNNIS", LatitudeDeg: 40.879444, LongitudeDeg: -73.703758},
	"BIGGY": {Ident: "BIGGY", LatitudeDeg: 40.419617, LongitudeDeg: -74.972703},
}

// LaGuardia's runway 13 departures as the CIFP draws them. None publishes a
// transition.
func laguardia13() []contract.Procedure {
	sid := func(ident string, legs ...contract.ProcedureLeg) contract.Procedure {
		return contract.Procedure{
			Kind: contract.ProcedureSID, Ident: ident, Runways: []string{"13"}, RadarVectored: true,
			Segments: []contract.ProcedureSegment{{
				Kind: contract.SegmentRunway, Transition: "RW13", Runways: []string{"13"}, Legs: legs,
			}},
		}
	}
	return []contract.Procedure{
		sid("GLDMN8", contract.ProcedureLeg{Path: "VI", CourseDeg: 134},
			contract.ProcedureLeg{Path: "CF", Fix: "KIWIE"}, contract.ProcedureLeg{Path: "TF", Fix: "VOBOZ"},
			contract.ProcedureLeg{Path: "TF", Fix: "GLDMN"}, contract.ProcedureLeg{Path: "FM", Fix: "GLDMN", CourseDeg: 335}),
		sid("NTHNS6", contract.ProcedureLeg{Path: "VI", CourseDeg: 134},
			contract.ProcedureLeg{Path: "CF", Fix: "KIWIE"}, contract.ProcedureLeg{Path: "TF", Fix: "NTHNS"},
			contract.ProcedureLeg{Path: "TF", Fix: "CNRSE"}, contract.ProcedureLeg{Path: "TF", Fix: "ASALT"},
			contract.ProcedureLeg{Path: "FM", Fix: "ASALT", CourseDeg: 224}),
		sid("TNNIS6", contract.ProcedureLeg{Path: "VI", CourseDeg: 134},
			contract.ProcedureLeg{Path: "CF", Fix: "JUTES"}, contract.ProcedureLeg{Path: "TF", Fix: "TNNIS"},
			contract.ProcedureLeg{Path: "VM", CourseDeg: 45}),
	}
}

// Out of LaGuardia for Washington on 24 October, filed "DCT BIGGY Q75 MXE
// CLIPR3", the clearance carried no departure: five SIDs are published, none
// has a transition, and nothing in the route named one. A controller assigns
// the departure that takes the aircraft toward its route, and off 13 that is
// GLDMN8: BIGGY is 54 miles southwest, and GLDMN8 reaches it in about 61 track
// miles, NTHNS6 in 63, and TNNIS6 turns northeast.
func TestADepartureIsAssignedTowardTheRouteWhenNoneIsNamed(t *testing.T) {
	airport := contract.Airport{
		ICAO: "KLGA", Name: "La Guardia", Country: "USA United States",
		LatitudeDeg: 40.77725, LongitudeDeg: -73.872611, ElevationFt: 21,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000, Procedures: laguardia13(),
	}
	fields := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch strings.ToUpper(strings.TrimSpace(icao)) {
		case "KLGA":
			return airport, true, nil
		case "KDCA":
			return contract.Airport{ICAO: "KDCA", Name: "Ronald Reagan Washington Ntnl"}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	inUse := contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "13"}, strings.EqualFold(icao, "KLGA"), nil
	})
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := laguardiaFixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
	h := working(t, "KLGA", "KLGA_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "KDCA", "altitude_ft": "30000"}),
		Airports: fields, Stations: stations(), Field: inUse, Fixes: fixes,
		Plans: filed(contract.FlightPlan{Destination: "KDCA", Route: "DCT BIGGY Q75 MXE CLIPR3"}),
	})
	text, clearance := issuedClearance(t, h, "clearance, Delta 1616, IFR to DCA as filed")

	assert.Equal(t, "GLDMN8", clearance.Departure)
	assert.Empty(t, clearance.DepartureNone)
	assert.Contains(t, text, "GLDMN eight departure")
	t.Log(text)
}

// Without a way to place fixes nothing is assigned by guesswork, as before.
func TestWithNoFixesNoDepartureIsGuessed(t *testing.T) {
	text, clearance := clearedOut(t, "05", []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, []string{"ANCOL"}),
		vectored("DEDKI5", []string{"05"}, []string{"DEDKI"}),
	}, contract.FlightPlan{Destination: "CYUL", Route: "DCT PLYMH V300 KEDAK"})
	assert.Empty(t, clearance.Departure)
	assert.Equal(t, "no_departure_procedure_matches_the_route", clearance.DepartureNone)
	_ = text
}
