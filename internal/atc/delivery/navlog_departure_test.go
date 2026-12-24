package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// Incheon's fixes where the file puts them.
var incheonFixes = map[string]contract.Fix{
	"D154J": {Ident: "D154J", LatitudeDeg: 37.358161, LongitudeDeg: 126.550239},
	"SEL11": {Ident: "SEL11", LatitudeDeg: 37.338764, LongitudeDeg: 126.718339},
	"SEL06": {Ident: "SEL06", LatitudeDeg: 37.372831, LongitudeDeg: 126.813753},
	"SEL":   {Ident: "SEL", LatitudeDeg: 37.413611, LongitudeDeg: 126.928361},
	"CG050": {Ident: "CG050", LatitudeDeg: 37.371778, LongitudeDeg: 126.585278},
	"CG100": {Ident: "CG100", LatitudeDeg: 37.271194, LongitudeDeg: 126.628833},
	"BELTU": {Ident: "BELTU", LatitudeDeg: 37.205, LongitudeDeg: 125.799722},
	"BINIL": {Ident: "BINIL", LatitudeDeg: 37.397, LongitudeDeg: 125.233139},
	"NOPIK": {Ident: "NOPIK", LatitudeDeg: 37.403333, LongitudeDeg: 125.651389},
}

// Incheon's 15L departures, cut down to the legs that decide this: SEL1S
// east to the Seoul VORTAC, BINI3C south and then west to BINIL.
func incheon15L() []contract.Procedure {
	sid := func(ident string, transitions []string, legs ...contract.ProcedureLeg) contract.Procedure {
		return contract.Procedure{
			Kind: contract.ProcedureSID, Ident: ident, Runways: []string{"15L"}, Transitions: transitions,
			Segments: []contract.ProcedureSegment{{
				Kind: contract.SegmentRunway, Transition: "RW15L", Runways: []string{"15L"}, Legs: legs,
			}},
		}
	}
	return []contract.Procedure{
		sid("SEL1S", []string{"SEL"},
			contract.ProcedureLeg{Path: "CF", Fix: "D154J"}, contract.ProcedureLeg{Path: "CF", Fix: "SEL11"},
			contract.ProcedureLeg{Path: "TF", Fix: "SEL06"}, contract.ProcedureLeg{Path: "TF", Fix: "SEL"}),
		sid("BINI3C", []string{"BINIL"},
			contract.ProcedureLeg{Path: "CF", Fix: "CG050"}, contract.ProcedureLeg{Path: "TF", Fix: "CG100"},
			contract.ProcedureLeg{Path: "TF", Fix: "BELTU"}, contract.ProcedureLeg{Path: "TF", Fix: "BINIL"}),
	}
}

func clearedOutOfIncheon(t *testing.T, plan contract.FlightPlan) delivery.Clearance {
	t.Helper()
	airport := contract.Airport{
		ICAO: "RKSI", Name: "Seoul Incheon Intl", Country: "KOR Korea",
		LatitudeDeg: 37.4625, LongitudeDeg: 126.4392, ElevationFt: 23,
		TransitionAltitudeFt: 14000, TransitionLevelFt: 15000, Procedures: incheon15L(),
	}
	fields := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch strings.ToUpper(strings.TrimSpace(icao)) {
		case "RKSI":
			return airport, true, nil
		case "ZUUU":
			return contract.Airport{ICAO: "ZUUU", Name: "Chengdu Shuangliu Intl"}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	inUse := contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "15L"}, strings.EqualFold(icao, "RKSI"), nil
	})
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := incheonFixes[strings.ToUpper(ident)]
		return fix, found, nil
	})
	h := working(t, "RKSI", "RKSI_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "ZUUU", "altitude_ft": "36000"}),
		Airports: fields, Stations: stations(), Field: inUse, Fixes: fixes, Plans: filed(plan),
	})
	_, clearance := issuedClearance(t, h, "clearance, Air Canada 21, IFR to Chengdu as filed")
	return clearance
}

// Out of Incheon in the south flow for Chengdu, filed "DCT NOPIK Y697 AGAVO",
// the clearance was SEL1S — east to the Seoul VORTAC — because nothing in the
// route string named a 15L departure and SEL1S measured shortest to NOPIK.
// BINI3C ends at BINIL, the next point on Y697 after NOPIK, which the
// planner's navlog lists (D61).
func TestTheDepartureEndingOnTheNavlogRouteIsAssigned(t *testing.T) {
	route := "DCT NOPIK Y697 AGAVO A591 IKEKA"

	measured := clearedOutOfIncheon(t, contract.FlightPlan{Destination: "ZUUU", Route: route})
	assert.Equal(t, "SEL1S", measured.Departure, "without the navlog, the shortest way to NOPIK")

	joined := clearedOutOfIncheon(t, contract.FlightPlan{Destination: "ZUUU", Route: route,
		Fixes: []contract.Fix{incheonFixes["NOPIK"], incheonFixes["BINIL"], {Ident: "ANSIM"}, {Ident: "AGAVO"}}})
	assert.Equal(t, "BINI3C", joined.Departure)
	assert.Equal(t, "BINIL", joined.DepartureTransition)
}
