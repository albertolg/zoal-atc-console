package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// The places AAL2 reported in klax/10, off 25R at Los Angeles on OSHNN1 with the BEALE
// transition: as it called, past DOCKR with WEILR still ahead, past WEILR, and level at
// 5,000 feet.
var (
	aal2Calling = contract.AircraftState{LatitudeDeg: 33.934807, LongitudeDeg: -118.429291,
		AltitudeFtMSL: 931, GroundspeedKts: 207, HeadingDeg: 262.9, VerticalSpeedFpm: 2000, SquawkCode: 3763}
	aal2BeforeWEILR = contract.AircraftState{LatitudeDeg: 33.926518, LongitudeDeg: -118.469572,
		AltitudeFtMSL: 1997, GroundspeedKts: 250, HeadingDeg: 234.2, VerticalSpeedFpm: 2000, SquawkCode: 3763}
	aal2PastWEILR = contract.AircraftState{LatitudeDeg: 33.86629, LongitudeDeg: -118.554192,
		AltitudeFtMSL: 4664, GroundspeedKts: 250, HeadingDeg: 229.7, VerticalSpeedFpm: 2000, SquawkCode: 3763}
	aal2Level = contract.AircraftState{LatitudeDeg: 33.852661, LongitudeDeg: -118.569005,
		AltitudeFtMSL: 5000, GroundspeedKts: 250, HeadingDeg: 207.8, SquawkCode: 3763}
)

// oshnn1Fixes is where AIRAC 2613 has the fixes of OSHNN1 off 25R.
var oshnn1Fixes = contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
	at, found := map[string][2]float64{
		"DOCKR": {33.931844, -118.458103}, "WEILR": {33.910433, -118.490931}, "SHAEF": {33.858956, -118.564492},
		"PEVEE": {33.697222, -118.520833}, "HOLTZ": {33.64455, -118.342997}, "OSHNN": {33.644603, -118.179664},
		"CAHIL": {33.906269, -117.944792}, "ZOOMM": {33.952614, -117.902475},
	}[ident]
	return contract.Fix{Ident: ident, LatitudeDeg: at[0], LongitudeDeg: at[1]}, found, nil
})

// offLosAngeles is AAL2 identified and told nothing about its level, as it was. The
// terminal area goes to 10,000 feet, with the centre above and around it.
func offLosAngeles(t *testing.T) *scenario.Harness {
	t.Helper()
	field := contract.Airport{
		ICAO: "KLAX", Name: "Los Angeles Intl", Country: "USA United States",
		LatitudeDeg: 33.9425, LongitudeDeg: -118.408, ElevationFt: 128,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
		MagneticVariationDeg: 11, MagneticVariationKnown: true,
		Procedures: []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "OSHNN1",
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentRunway, Transition: "RW25R", Runways: []string{"25R"}, Legs: []contract.ProcedureLeg{
					{Path: "VA", AltitudeFt: 640, AltitudeRule: "+"},
					{Fix: "DOCKR", Path: "DF", AltitudeFt: 3000, AltitudeRule: "-"},
					{Fix: "WEILR", Path: "TF", AltitudeFt: 5000, AltitudeRule: "-"},
					{Fix: "SHAEF", Path: "TF"}, {Fix: "PEVEE", Path: "TF"}}},
				{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
					{Fix: "PEVEE", Path: "IF"}, {Fix: "HOLTZ", Path: "TF"}, {Fix: "OSHNN", Path: "TF"}}},
				{Kind: contract.SegmentEnroute, Transition: "BEALE", Legs: []contract.ProcedureLeg{
					{Fix: "OSHNN", Path: "IF"},
					{Fix: "CAHIL", Path: "TF", AltitudeFt: 15000, AltitudeRule: "+"},
					{Fix: "ZOOMM", Path: "TF", AltitudeFt: 16000, AltitudeRule: "+"}}},
			},
		}},
	}
	board := cleared("3763", 35000)
	board.strip.Facility, board.strip.IssuedBy, board.strip.DestinationICAO = "KLAX", "KLAX_DEL", "KJFK"
	board.strip.ClimbVia, board.strip.DepartureProcedure, board.strip.DepartureTransition = true, "OSHNN1", "BEALE"
	station := contract.StationView{ID: "KLAX_DEP", Facility: "KLAX", Name: "SOCAL DEPARTURE",
		Role: contract.RoleDeparture, FrequencyHz: departureChannel}
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
		}},
		Strips: board, Fixes: oshnn1Fixes,
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return field, true, nil
		}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			if altitudeFt <= 10000 && milesFrom(field.LatitudeDeg, field.LongitudeDeg, latitude, longitude) <= 25 {
				return station, true, nil
			}
			return contract.StationView{ID: "KZLA_CTR_135500", Facility: "KZLA", Name: "LOS ANGELES CENTER",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
	})
	h.Station(station)
	handedUp(t, h, contract.WorldView{Ownship: aal2Calling}, "25R")
	said := checksIn(t, h, contract.WorldView{Ownship: aal2Calling})
	require.NotContains(t, said, "climb and maintain", "the SID is the climb")
	return h
}

// AAL2 flew level at 5,000 feet for three and a half minutes with 10,000 free above it.
// The altitudes its transition names, at or above 15,000 and 16,000, were taken for where
// its climb stopped.
func TestAnAircraftLevelledOnItsSIDUnderTheTopOfItIsClimbed(t *testing.T) {
	h := offLosAngeles(t)
	assert.NotContains(t, reported(t, h, contract.WorldView{Ownship: aal2PastWEILR}), "climb and maintain", "still climbing on the SID")
	assert.Contains(t, reported(t, h, contract.WorldView{Ownship: aal2Level}), "climb and maintain one zero thousand, expect higher from")
	require.NotNil(t, departureState(t, h).Climb)
	assert.Equal(t, 10000, departureState(t, h).Climb.AltitudeFt)
}

// One that holds an altitude early keeps it while a fix to be crossed at or below one is
// ahead, and so does one that climbs through an altitude the SID names.
func TestAnAircraftLevelledBeforeACrossingIsNotClimbedOverIt(t *testing.T) {
	h := offLosAngeles(t)
	early := aal2BeforeWEILR
	early.AltitudeFtMSL, early.VerticalSpeedFpm = 3000, 0
	assert.NotContains(t, reported(t, h, contract.WorldView{Ownship: early}), "climb and maintain")
	through := aal2Level
	through.VerticalSpeedFpm = 1800
	assert.NotContains(t, reported(t, h, contract.WorldView{Ownship: through}), "climb and maintain")
	assert.Nil(t, departureState(t, h).Climb)
}
