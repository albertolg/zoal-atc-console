package delivery_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// fieldIn is a field with a country on it, as the dataset publishes one. A
// field in the fixtures keeps its coordinates, so the aircraft the harness
// places there passes the position check.
func fieldIn(icao, name, country string) contract.Airports {
	latitude, longitude := 43.0, -79.0
	if known, found := fields[strings.ToUpper(strings.TrimSpace(icao))]; found {
		latitude, longitude = known.LatitudeDeg, known.LongitudeDeg
	}
	airport := contract.Airport{
		ICAO: icao, Name: name, Country: country,
		LatitudeDeg: latitude, LongitudeDeg: longitude, ElevationFt: 500,
		TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
	}
	return contract.AirportsFunc(func(_ context.Context, asked string) (contract.Airport, bool, error) {
		if !strings.EqualFold(strings.TrimSpace(asked), icao) {
			return contract.Airport{}, false, nil
		}
		return airport, true, nil
	})
}

func positionsAt(facility string) contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if !strings.EqualFold(icao, facility) {
			return nil, nil
		}
		return []contract.StationView{
			{ID: facility + "_DEL", Facility: facility, Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: facility + "_GND", Facility: facility, Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: facility + "_DEP", Facility: facility, Role: contract.RoleDeparture, FrequencyHz: departureChannel},
		}, nil
	})
}

// worked is a Delivery working one field, with that field's own country on it,
// so the profile is chosen from a published fact rather than an identifier.
func worked(t *testing.T, icao, name, country string, model contract.LanguageModel) *scenario.Harness {
	t.Helper()
	return working(t, icao, icao+"_DEL", delivery.Dependencies{
		Model: model, Airports: fieldIn(icao, name, country),
		Stations: positionsAt(icao), Plans: nothingFiled(),
	})
}

// requesting is the pilot asking for a clearance to the field they are at, so
// one fixture works for a Canadian and an American aerodrome alike.
func requesting(icao string) judgementStub {
	return judgementStub{Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": icao, "altitude_ft": "23000"}}
}

// profileWasRecognised reads the controller's own record of whether the field
// named a jurisdiction it knows, rather than re-deriving it from the country.
func profileWasRecognised(t *testing.T, result atcruntime.Result) bool {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "delivery.profile_selected" {
			continue
		}
		var payload struct {
			Recognised bool `json:"recognised"`
		}
		require.NoError(t, json.Unmarshal(event.Payload, &payload))
		return payload.Recognised
	}
	t.Fatal("the controller recorded no profile at all")
	return false
}

// The country comes from the dataset, not from the first letter of the
// identifier.
func TestTheFieldsOwnCountryChoosesWhoseRulesApply(t *testing.T) {
	canada := worked(t, "CYYZ", "Toronto Lester B Pearson Intl", "CAN Canada",
		&speaking{turns: []judgementStub{requesting("CYYZ")}})
	_, err := canada.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	assert.Equal(t, "canada/controlled", deliveryState(t, canada).Profile)

	faa := worked(t, "KSFO", "San Francisco Intl", "USA United States",
		&speaking{turns: []judgementStub{requesting("KSFO")}})
	_, err = faa.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	assert.Equal(t, "faa/controlled", deliveryState(t, faa).Profile)
}

// A field whose country cannot be read is worked under a default that is
// recorded. Scenery authors type this field by hand, so values such as "U.S."
// occur.
func TestAnUnreadableCountryIsWorkedUnderARecordedDefault(t *testing.T) {
	for _, country := range []string{"", "U.S.", "UnitedStates", "ZW", "Sanaa"} {
		h := worked(t, "CYYZ", "Somewhere", country,
			&speaking{turns: []judgementStub{requesting("CYYZ")}})
		_, err := h.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
		require.NoError(t, err)
		assert.Equal(t, "canada/controlled", deliveryState(t, h).Profile,
			"country %q should fall to the recorded default", country)
	}
}

// The record says whether the field named a known jurisdiction. The clearance
// sounds the same either way, so nothing else would show it.
func TestTheRecordSaysWhetherTheJurisdictionWasRecognised(t *testing.T) {
	known := worked(t, "CYYZ", "Toronto", "CAN Canada",
		&speaking{turns: []judgementStub{requesting("CYYZ")}})
	result, err := known.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	assert.True(t, profileWasRecognised(t, result))

	guessed := worked(t, "CYYZ", "Toronto", "Unied States",
		&speaking{turns: []judgementStub{requesting("CYYZ")}})
	result, err = guessed.Pilot(context.Background(), "delivery, test one two three, IFR, flight level two three zero")
	require.NoError(t, err)
	assert.False(t, profileWasRecognised(t, result),
		"a country nobody could read must not look like a jurisdiction somebody chose")
}

// Under the Canadian order a departure clearance may normally be acknowledged
// with the callsign and the assigned code (TC AIM 2026-1 RAC 6.1). Under the
// FAA order every item read back must be correct, and an item never read back
// is not one (7110.65BB 2-4-3).
func TestWhatCountsAsAReadbackFollowsTheProfile(t *testing.T) {
	codeOnly := func(clearance delivery.Clearance) judgementStub {
		return judgementStub{Intent: "readback", Confidence: 0.95,
			Slots: map[string]string{"squawk": clearance.Squawk}}
	}

	canada := &speaking{turns: []judgementStub{requesting("CYYZ")}}
	h := worked(t, "CYYZ", "Toronto Lester B Pearson Intl", "CAN Canada", canada)
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR, flight level two three zero")
	canada.turns = append(canada.turns, codeOnly(clearance))
	// The same verdict the FAA half gets below: the level did not come back.
	canada.readback = leftOut("altitude", "23000")

	accepted, err := h.Pilot(context.Background(), "squawk "+clearance.Squawk+", test one two three")
	require.NoError(t, err)
	require.NotNil(t, accepted.Transmission)
	assert.Contains(t, accepted.Transmission.Text, "readback correct",
		"the code is the acknowledgement under the Canadian order")

	faa := &speaking{turns: []judgementStub{requesting("KSFO")}}
	// The FAA order requires the level back, so a code-only readback leaves one
	// out. The Canadian one does not. Delivery tells the shared check which
	// through Instruction.Must.
	faa.readback = leftOut("altitude", "23000")
	k := worked(t, "KSFO", "San Francisco Intl", "USA United States", faa)
	_, american := issuedClearance(t, k, "delivery, test one two three, IFR, flight level two three zero")
	faa.turns = append(faa.turns, codeOnly(american))

	refused, err := k.Pilot(context.Background(), "squawk "+american.Squawk+", test one two three")
	require.NoError(t, err)
	require.NotNil(t, refused.Transmission)
	assert.Equal(t, "TEST123, read back altitude.", refused.Transmission.Text,
		"a level never read back is an item that was not read back at all, which "+
			"is asked for rather than corrected")
	assert.Empty(t, rejectedElement(t, refused), "the pilot said nothing wrong")
	assert.False(t, deliveryState(t, k).Clearance.ReadBack)
}
