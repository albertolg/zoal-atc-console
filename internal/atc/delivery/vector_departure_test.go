package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// Out of Thunder Bay for Winnipeg on 14 November, filed "DCT GABOV DCT GOVIT
// NORAK6" west, ACA4418 was cleared on the LESIS4, whose first fix is 29 miles
// south-east of the field, and vectored toward it. CYQT also publishes CYQT1
// off the same runway: no fixes at all, a radar-vector departure that goes
// whichever way the aircraft is vectored. Where every departure that publishes
// a path leads away from the route, that is the one assigned.
func TestAVectorDepartureIsAssignedWhenEveryPublishedPathGoesTheWrongWay(t *testing.T) {
	thunderBay := contract.Airport{
		ICAO: "CYQT", Name: "Thunder Bay", Country: "CAN Canada",
		LatitudeDeg: 48.371997, LongitudeDeg: -89.321706, ElevationFt: 653,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
		Procedures: []contract.Procedure{
			{Kind: contract.ProcedureSID, Ident: "CYQT1", Runways: []string{"25"}, RadarVectored: true,
				Segments: []contract.ProcedureSegment{{Kind: contract.SegmentRunway, Transition: "RW25",
					Runways: []string{"25"}, Legs: []contract.ProcedureLeg{{Path: "VA", CourseDeg: 254, AltitudeFt: 1700}}}}},
			{Kind: contract.ProcedureSID, Ident: "LESIS4", Runways: []string{"25"}, RadarVectored: true,
				Segments: []contract.ProcedureSegment{{Kind: contract.SegmentRunway, Transition: "RW25",
					Runways: []string{"25"}, Legs: []contract.ProcedureLeg{
						{Path: "VA", CourseDeg: 254, AltitudeFt: 1700}, {Path: "VM", CourseDeg: 254},
						{Path: "DF", Fix: "LESIS"}}}}},
		},
	}
	places := map[string]contract.Fix{
		"LESIS": {Ident: "LESIS", LatitudeDeg: 48.0989, LongitudeDeg: -88.7914},
		"GABOV": {Ident: "GABOV", LatitudeDeg: 49.476922, LongitudeDeg: -94.046736},
	}
	fields := contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
		switch strings.ToUpper(strings.TrimSpace(icao)) {
		case "CYQT":
			return thunderBay, true, nil
		case "CYWG":
			return contract.Airport{ICAO: "CYWG", Name: "James A Richardson Intl"}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	inUse := contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		return contract.RunwayInUse{Runway: "25"}, strings.EqualFold(icao, "CYQT"), nil
	})
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		fix, found := places[strings.ToUpper(ident)]
		return fix, found, nil
	})
	h := working(t, "CYQT", "CYQT_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYWG", "altitude_ft": "36000"}),
		Airports: fields, Stations: stations(), Field: inUse, Fixes: fixes,
		Plans: filed(contract.FlightPlan{Destination: "CYWG", Route: "DCT GABOV DCT GOVIT NORAK6"}),
	})
	text, clearance := issuedClearance(t, h, "clearance, Air Canada 4418, IFR to Winnipeg as filed")
	assert.Equal(t, "CYQT1", clearance.Departure)
	t.Log(text)
}
