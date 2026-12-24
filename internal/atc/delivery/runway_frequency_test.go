package delivery_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
)

// montrealDepartures is a field with two departure positions, the way Montreal
// publishes 120.425 and 124.65, and a runway in use whose flow says which.
func clearedWithRunwayFrequency(t *testing.T, published contract.FrequencyHz) delivery.Clearance {
	t.Helper()
	fields, _ := departingUnder(t, "CAN Canada", "06L", nil)
	field := contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
		if !strings.EqualFold(icao, "CYYZ") {
			return contract.RunwayInUse{}, false, nil
		}
		return contract.RunwayInUse{Runway: "06L", Flow: "06 Runways", DepartureFrequencyHz: published}, true, nil
	})
	directory := contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		if !strings.EqualFold(icao, "CYYZ") {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "CYYZ_DEL", Facility: "CYYZ", Role: contract.RoleDelivery, FrequencyHz: deliveryChannel},
			{ID: "CYYZ_GND", Facility: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121650000},
			{ID: "CYYZ_DEP", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 120425000},
			{ID: "CYYZ_DEP_2", Facility: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 124650000},
		}, nil
	})
	h := working(t, "CYYZ", "CYYZ_DEL", delivery.Dependencies{
		Model: judging("clearance_request", 0.95,
			map[string]string{"destination_icao": "CYUL", "altitude_ft": "29000"}),
		Airports: fields, Stations: directory, Plans: nothingFiled(), Field: field,
	})
	_, clearance := issuedClearance(t, h, "delivery, test one two three, IFR to CYUL, flight level two niner zero")
	return clearance
}

// Out of Montreal the clearance said 120.425 and Tower, after takeoff off 06L,
// said 124.65. The field publishes 124.65 for departures in its 06 flow, and
// that is the frequency the clearance names.
func TestTheClearanceNamesTheRunwaysPublishedDepartureFrequency(t *testing.T) {
	clearance := clearedWithRunwayFrequency(t, 124650000)
	assert.Equal(t, contract.FrequencyHz(124650000), clearance.DepartureFrequencyHz)
}

// A frequency no departure position at the field is published on is not one
// to send a pilot to, and the clearance names a position that exists instead.
func TestARunwayFrequencyNoDeparturePositionHasIsNotNamed(t *testing.T) {
	clearance := clearedWithRunwayFrequency(t, 119900000)
	assert.Equal(t, contract.FrequencyHz(120425000), clearance.DepartureFrequencyHz)
}
