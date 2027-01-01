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

// An aircraft cleared "climb via SID" stops at the top of the SID, and the rest of
// this position's own sky is given to it there.

// The places AAL1868 reported in kmia/2, off 08R at Miami on GLADZ4: as it called,
// passing 4,043 feet, level at 5,000, and as it was handed on, still at 5,000.
var (
	aal1868Calling = contract.AircraftState{LatitudeDeg: 25.802829, LongitudeDeg: -80.252936,
		AltitudeFtMSL: 843, GroundspeedKts: 208, HeadingDeg: 87.5, VerticalSpeedFpm: 2000, SquawkCode: 3763}
	aal1868Climbing = contract.AircraftState{LatitudeDeg: 25.821332, LongitudeDeg: -80.13768,
		AltitudeFtMSL: 4043, GroundspeedKts: 250, HeadingDeg: 32.7, VerticalSpeedFpm: 2000, SquawkCode: 3763}
	aal1868Level = contract.AircraftState{LatitudeDeg: 25.886169, LongitudeDeg: -80.150733,
		AltitudeFtMSL: 5000, GroundspeedKts: 250, HeadingDeg: 350.5, SquawkCode: 3763}
	aal1868PastDEALZ = contract.AircraftState{LatitudeDeg: 25.951411, LongitudeDeg: -80.176424,
		AltitudeFtMSL: 5000, GroundspeedKts: 250, HeadingDeg: 341.3, SquawkCode: 3763}
	aal1868Leaving = contract.AircraftState{LatitudeDeg: 25.968971, LongitudeDeg: -80.18292,
		AltitudeFtMSL: 5000, GroundspeedKts: 250, HeadingDeg: 341.9, SquawkCode: 3763}
)

// gladz4Fixes is where AIRAC 2613 has the fixes of GLADZ4.
var gladz4Fixes = contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
	at, found := map[string][2]float64{
		"CSALT": {25.806489, -80.160644}, "DEALZ": {25.894017, -80.157327}, "LIIVV": {25.988308, -80.190144},
		"GAYTR": {25.785011, -80.728872}, "GLADZ": {25.644778, -81.241358},
	}[ident]
	return contract.Fix{Ident: ident, LatitudeDeg: at[0], LongitudeDeg: at[1]}, found, nil
})

// offMiami is AAL1868 identified and told nothing about its level, as it was. Miami's
// terminal area goes to 7,000 feet and fourteen and a half miles out, with the centre above
// and around it. dealzFt is an altitude to cross DEALZ at or below, zero for none as
// published.
func offMiami(t *testing.T, dealzFt int) *scenario.Harness {
	t.Helper()
	dealz := contract.ProcedureLeg{Fix: "DEALZ", Path: "TF"}
	if dealzFt > 0 {
		dealz.AltitudeFt, dealz.AltitudeRule = dealzFt, "-"
	}
	miami := contract.Airport{
		ICAO: "KMIA", Name: "Miami Intl", Country: "USA United States",
		LatitudeDeg: 25.7954, LongitudeDeg: -80.2901, ElevationFt: 9,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
		MagneticVariationDeg: -7, MagneticVariationKnown: true,
		Procedures: []contract.Procedure{{
			Kind: contract.ProcedureSID, Ident: "GLADZ4",
			Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentRunway, Transition: "RW08B", Runways: []string{"08L", "08R"}, Legs: []contract.ProcedureLeg{
					{Path: "VA", AltitudeFt: 520, AltitudeRule: "+"}, {Fix: "CSALT", Path: "DF"}, dealz, {Fix: "LIIVV", Path: "TF"},
					{Fix: "GAYTR", Path: "TF", AltitudeFt: 5000, AltitudeRule: "+"}}},
				{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{
					{Fix: "GAYTR", Path: "IF", AltitudeFt: 5000, AltitudeRule: "+"}, {Fix: "GLADZ", Path: "TF"}}},
			},
		}},
	}
	board := cleared("3763", 36000)
	board.strip.Facility, board.strip.IssuedBy, board.strip.DestinationICAO = "KMIA", "KMIA_DEL", "KSAN"
	board.strip.ClimbVia, board.strip.DepartureProcedure = true, "GLADZ4"
	station := contract.StationView{ID: "KMIA_DEP", Facility: "KMIA", Name: "MIAMI DEPARTURE",
		Role: contract.RoleDeparture, FrequencyHz: departureChannel}
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "36000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "7000"}},
		}},
		Strips: board, Fixes: gladz4Fixes,
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return miami, true, nil
		}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			if altitudeFt <= 7000 && milesFrom(miami.LatitudeDeg, miami.LongitudeDeg, latitude, longitude) <= 14.5 {
				return station, true, nil
			}
			return contract.StationView{ID: "KZMA_CTR_135600", Facility: "KZMA", Name: "MIAMI OCEANIC",
				Role: contract.RoleCenter, FrequencyHz: centreChannel}, true, nil
		}),
	})
	h.Station(station)
	handedUp(t, h, contract.WorldView{Ownship: aal1868Calling}, "08R")
	said := checksIn(t, h, contract.WorldView{Ownship: aal1868Calling})
	require.NotContains(t, said, "climb and maintain", "the SID is the climb until its top")
	return h
}

// AAL1868 flew level at 5,000 feet for a minute and a half with 7,000 free above it,
// and was handed on there, under and among the arrivals.
func TestAnAircraftAtTheTopOfItsSIDIsClimbedToTheTopOfThisAirspace(t *testing.T) {
	h := offMiami(t, 0)

	assert.Contains(t, reported(t, h, contract.WorldView{Ownship: aal1868Climbing}),
		"climb and maintain seven thousand, expect higher from Miami Oceanic")
	require.NotNil(t, departureState(t, h).Climb)
	assert.Equal(t, 7000, departureState(t, h).Climb.AltitudeFt)

	_, err := h.Pilot(context.Background(), "climb and maintain seven thousand, test one two three")
	require.NoError(t, err)
	nearTheTop := aal1868Level
	nearTheTop.AltitudeFtMSL, nearTheTop.VerticalSpeedFpm = 6100, 2000
	assert.Contains(t, reported(t, h, contract.WorldView{Ownship: nearTheTop}), "contact Miami Oceanic")
}

// Below the top it is flying the SID, and nothing is said.
func TestAnAircraftStillClimbingItsSIDIsNotGivenALevel(t *testing.T) {
	h := offMiami(t, 0)
	low := aal1868Climbing
	low.AltitudeFtMSL = 3200
	assert.NotContains(t, reported(t, h, contract.WorldView{Ownship: low}), "climb")
	assert.Nil(t, departureState(t, h).Climb)
}

// The climb waits for traffic and for nothing else: it comes on the first report the
// traffic is gone, and the handoff at the boundary does not wait for it.
func TestTheClimbOffTheTopOfASIDWaitsForTrafficAndTheHandoffDoesNot(t *testing.T) {
	above := func(own contract.AircraftState) contract.WorldView {
		return alongside(contract.WorldView{Ownship: own}, "above", own.HeadingDeg, 2, 6000)
	}
	t.Run("gone", func(t *testing.T) {
		h := offMiami(t, 0)
		assert.NotContains(t, reported(t, h, above(aal1868Level)), "climb and maintain")
		assert.Contains(t, reported(t, h, contract.WorldView{Ownship: aal1868PastDEALZ}), "climb and maintain seven thousand")
	})
	t.Run("still there", func(t *testing.T) {
		h := offMiami(t, 0)
		assert.NotContains(t, reported(t, h, above(aal1868Level)), "climb and maintain")
		assert.Contains(t, reported(t, h, above(aal1868Leaving)), "contact Miami Oceanic")
	})
}

// "Climb and maintain" cancels what the SID publishes, so a fix to be crossed at or
// below an altitude is flown past first.
func TestAClimbDoesNotCancelACrossingStillAheadOnTheSID(t *testing.T) {
	h := offMiami(t, 5000)
	assert.NotContains(t, reported(t, h, contract.WorldView{Ownship: aal1868Level}), "climb and maintain")
	assert.Contains(t, reported(t, h, contract.WorldView{Ownship: aal1868PastDEALZ}), "climb and maintain seven thousand")
}

// ROU1651, cleared to climb via its SID, was stopped at 2,000 feet for another
// departure and left there: what it was owed was the flight level it had been told to
// expect, which is not this position's to give.
func TestAClimbViaSIDStoppedForTrafficIsClimbedAgain(t *testing.T) {
	board := cleared("4776", 35000)
	board.strip.ClimbVia = true
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "35000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "4000"}},
		}},
		Airports: airports(), Airspace: terminal(), Strips: board, Levels: bookWith("ac22", 5000),
	})
	h.World(squawking(out(4, 45, 2500), 4776))
	_, err := h.Pilot(context.Background(), "departure, climbing via the SID")
	require.NoError(t, err)

	require.Contains(t, reported(t, h, squawking(behindAt(out(6, 45, 5000), 5000), 4776)), "descend and maintain four thousand")
	_, err = h.Pilot(context.Background(), "descend and maintain four thousand, test one two three")
	require.NoError(t, err)

	// The encounter closes on one report and the climb comes on the next.
	reported(t, h, squawking(out(9, 45, 4000), 4776))
	assert.Contains(t, reported(t, h, squawking(out(9, 45, 4000), 4776)), "climb and maintain one two thousand")
}
