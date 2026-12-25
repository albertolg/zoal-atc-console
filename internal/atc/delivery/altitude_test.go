package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// ottawaAirspace is the published boundary over CYOW: the tower's control zone
// at the field, a Class C terminal area to 12,500 feet, and Montreal Centre
// above it.
func ottawaAirspace() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
		switch {
		case altitudeFt <= 3000:
			return contract.StationView{
				ID: "CYOW_TWR", Facility: "CYOW", Role: contract.RoleTower,
			}, true, nil
		case altitudeFt <= 12500:
			// The boundary file lists the Ottawa terminal area under CYND, a
			// neighbouring field the same facility serves.
			return contract.StationView{
				ID: "CYND_APP", Facility: "CYND", Name: "Ottawa/Gatineau",
				Role: contract.RoleApproach,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", Role: contract.RoleCenter,
		}, true, nil
	})
}

func clearing(t *testing.T, model contract.LanguageModel, sky contract.Airspace) *scenario.Harness {
	t.Helper()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Stations: stations(),
		Weather: reporting(observedAt), Airspace: sky,
	})
}

// A facility may clear an aircraft only into airspace it holds. Ottawa Terminal
// tops out at 12,500 feet, so a flight filed for FL340 is cleared to twelve
// thousand and told when to expect the rest (4-3-2 e.3).
func TestTheInitialClimbIsBoundedByTheAirspaceTheFacilityOwns(t *testing.T) {
	h := clearing(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "34000",
	}), ottawaAirspace())

	text, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee yankee zulu, flight level three four zero")

	assert.Contains(t, text, "climb and maintain one two thousand")
	assert.Contains(t, text, "expect flight level three four zero, one zero minutes after departure",
		"the comma keeps the level and the time from running together in the transcriber")
	assert.NotContains(t, text, "climb and maintain flight level three four zero")

	assert.Equal(t, 12000, clearance.InitialFt, "the top of this facility's own airspace")
	assert.Equal(t, 34000, clearance.AltitudeFt, "and the level they are working toward")
	assert.Equal(t, "bounded_by_this_facility_airspace", clearance.InitialFrom)
}

// A level inside this facility's airspace is issued whole (4-3-2 e.2).
func TestALevelInsideThisFacilitysAirspaceIsClearedWhole(t *testing.T) {
	h := clearing(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "8000",
	}), ottawaAirspace())

	text, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee yankee zulu, eight thousand")

	assert.Contains(t, text, "climb and maintain eight thousand")
	assert.NotContains(t, text, "expect")
	assert.Zero(t, clearance.InitialFt, "nothing was held down")
	assert.Equal(t, 8000, clearance.AltitudeFt)
}

// With no boundary to read, the pilot's requested level stands. The radar
// positions apply the same rule to refusing a climb.
func TestWithNoAirspaceAtAllTheRequestedLevelIsClearedWhole(t *testing.T) {
	h := clearing(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "34000",
	}), nil)

	text, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee yankee zulu, flight level three four zero")

	assert.Contains(t, text, "climb and maintain flight level three four zero")
	assert.Zero(t, clearance.InitialFt)
}

// The strip carries the assigned level and the cruise level as separate facts.
// Departure cannot confirm a level above its own airspace, so it needs the
// assigned one, and later positions need the cruise.
func TestTheStripCarriesTheAssignedLevelAndTheCruise(t *testing.T) {
	record := newBoard()
	h := working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model:    askingFor("CYYZ", "34000"),
		Airports: airports(), Stations: stations(), Weather: reporting(observedAt),
		Airspace: ottawaAirspace(), Strips: record,
	})

	_, clearance := issuedClearance(t, h, "IFR to CYYZ, flight level three four zero")
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: clearance.ID, Delivered: true,
	})
	require.NoError(t, err)

	strip, held := record.standing(t)
	require.True(t, held)
	assert.Equal(t, 12000, strip.AltitudeFt, "what the aircraft may climb to now")
	assert.Equal(t, 34000, strip.CruiseAltitudeFt, "and where it is going")
}

// askingFor is a pilot requesting a clearance to somewhere at some level.
func askingFor(destination, altitudeFt string) *speaking {
	return &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": destination, "altitude_ft": altitudeFt},
	}}}
}

// The ceiling is the terminal area's, not the control zone's. One facility
// serves several fields, so the area over Ottawa is filed under CYND, and
// requiring the identifier to match would stop the search at three thousand
// feet.
func TestTheCeilingIsTheTerminalAreaAndNotTheControlZone(t *testing.T) {
	h := clearing(t, judging("clearance_request", 0.95, map[string]string{
		"destination_icao": "CYYZ", "altitude_ft": "34000",
	}), ottawaAirspace())

	_, clearance := issuedClearance(t, h,
		"delivery, test one two three, IFR to charlie yankee yankee zulu, flight level three four zero")

	assert.Equal(t, 12000, clearance.InitialFt,
		"the top of the terminal area, not the top of the tower's zone")
	assert.NotEqual(t, 3000, clearance.InitialFt)
}
