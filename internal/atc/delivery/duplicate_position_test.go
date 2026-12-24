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

// Several positions for one role is not the same fact as several frequencies
// for it, and this controller was counting the wrong one.
//
// A field routinely publishes a role more than once — a tower listed for each
// end of the field, a ground position listed per terminal — with every entry
// naming the same number. Counting the entries made one answer look like
// several, so a pilot was sent to a named role with no number to protect them
// from an ambiguity that did not exist. Ground found this at CYOW and fixed it
// by counting channels; this is the same fix in the position that issues the
// clearance.
//
// Where the numbers genuinely differ the first published is named: every
// frequency a field publishes for a role reaches it, so there is no wrong one.

func duplicated(role contract.Role, channel contract.FrequencyHz, extra ...contract.StationView) contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if icao != "CYYZ" {
			return nil, nil
		}
		return append([]contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_1", Facility: "CYYZ", Role: role, FrequencyHz: channel},
			{ID: "CYYZ_2", Facility: "CYYZ", Role: role, FrequencyHz: channel},
		}, extra...), nil
	})
}

// One departure sector listed twice is one departure sector.
func TestADeparturePositionPublishedTwiceOnOneNumberIsNamed(t *testing.T) {
	fields, inUse := departing(t, "05", []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, nil),
	})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: duplicated(contract.RoleDeparture, departureChannel),
		Plans: nothingFiled(), Field: inUse,
	})

	text, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	assert.Equal(t, departureChannel, clearance.DepartureFrequencyHz)
	assert.Contains(t, text, "departure frequency one two eight point one seven five")
}

// clearedToOttawa is a flight cleared out of Toronto where the Ground position
// is published twice on one number, and about to read the clearance back.
func clearedToOttawa(t *testing.T) (*scenario.Harness, *speaking, delivery.Clearance) {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYOW", "altitude_ft": "8000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: airports(), Weather: reporting(observedAt),
		Stations: duplicated(contract.RoleGround, groundChannel),
	})
	_, clearance := issuedClearance(t, h, "IFR to CYOW, eight thousand")
	model.turns = append(model.turns, correctReadback(clearance))
	return h, model, clearance
}

// And the same for the position the pilot is sent to next, which is the half a
// pilot acts on within the minute.
func TestAGroundPositionPublishedTwiceOnOneNumberIsNamed(t *testing.T) {
	h, _, clearance := clearedToOttawa(t)

	result, err := h.Pilot(context.Background(), "cleared to CYOW, eight thousand, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, readback correct. Contact Ground one two one point niner "+
		"when ready to taxi.", result.Transmission.Text)
	assert.True(t, deliveryState(t, h).HandedToGround)
}

// Genuinely different numbers are named too, and it is the first of them until
// something says otherwise.
//
// Toronto publishes both departure sectors under the same word "Departures", so
// the names carry no split for `contract.Sectors` to read and there is nothing
// to choose with. Naming one is still right: routing assigns a transcript by
// the frequency the pilot keyed up on, one Departure module answers on both, and
// a pilot given neither is the only one who has to go and find it.
func TestTwoDepartureSectorsOnDifferentNumbersAreStillNamed(t *testing.T) {
	fields, inUse := departing(t, "05", []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, nil),
	})
	twoSectors := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_DEP_E", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 128800000, Name: "Departures"},
			{ID: "CYYZ_DEP_W", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 127575000, Name: "Departures"},
		}, nil
	})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: twoSectors, Plans: nothingFiled(), Field: inUse,
	})

	text, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	assert.Equal(t, contract.FrequencyHz(128800000), clearance.DepartureFrequencyHz)
	assert.Contains(t, text, "departure frequency one two eight point eight")
}

// And where the field's names do say which sector works the aircraft, that is
// the one named rather than the first published.
func TestTheSectorThatWorksTheAircraftIsNamedOverTheFirstPublished(t *testing.T) {
	fields, inUse := departing(t, "05", []contract.Procedure{
		vectored("ANCOL5", []string{"05"}, nil),
	})
	threeGrounds := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		return []contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_GND_S", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
			{ID: "CYYZ_GND_N", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121650000, Name: "Ground North"},
		}, nil
	})
	northApron := contract.SectorsFunc(func(_ context.Context, facility string,
		role contract.Role, _ contract.AircraftState) (contract.StationView, bool, error) {
		if role != contract.RoleGround {
			return contract.StationView{}, false, nil
		}
		return contract.StationView{
			ID: "CYYZ_GND_N", Facility: "CYYZ", Role: contract.RoleGround,
			FrequencyHz: 121650000, Name: "Ground North",
		}, true, nil
	})
	model := &speaking{turns: []judgementStub{{
		Intent: "clearance_request", Confidence: 0.95,
		Slots: map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"},
	}}}
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: model, Airports: fields, Stations: threeGrounds, Sectors: northApron,
		Plans: nothingFiled(), Field: inUse,
	})
	_, clearance := issuedClearance(t, h, "IFR to CYUL, flight level two niner zero")
	model.turns = append(model.turns, correctReadback(clearance))

	sent, err := h.Pilot(context.Background(),
		"cleared to CYUL, flight level two niner zero, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "Contact Ground one two one point six five",
		"the aircraft is on the north apron, and Ground South is what was published first")
}

// Out of Incheon on 2 November, a clearance readback naming the departure
// frequency was taken for the pilot leaving for Ground and nothing answered
// it. Only the Ground channel this position named is the pilot leaving.
func TestOnlyTheGroundChannelSaidBackIsThePilotLeaving(t *testing.T) {
	h, model, clearance := clearedToOttawa(t)
	_, err := h.Pilot(context.Background(), "cleared to CYOW, eight thousand, squawk "+clearance.Squawk)
	require.NoError(t, err)
	require.True(t, deliveryState(t, h).HandedToGround)
	assert.Equal(t, groundChannel, deliveryState(t, h).GroundHz)

	leaving, err := h.Pilot(context.Background(), "121.9, good day")
	require.NoError(t, err)
	assert.Nil(t, leaving.Transmission)
	assert.Equal(t, "delivery_handoff_read_back", leaving.NoActionReason)

	model.turns = append(model.turns, judgementStub{Intent: "radio_check", Confidence: 0.95})
	other, err := h.Pilot(context.Background(), "departure frequency 128.175, delivery, radio check")
	require.NoError(t, err)
	assert.NotEqual(t, "delivery_handoff_read_back", other.NoActionReason,
		"another channel said is not the pilot leaving for Ground")
}
