package contract_test

import (
	"context"
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestPilotStationName(t *testing.T) {
	airports := contract.AirportsFunc(func(_ context.Context, facility string) (contract.Airport, bool, error) {
		switch facility {
		case "CYOW":
			return contract.Airport{City: "Ottawa"}, true, nil
		case "KABC":
			return contract.Airport{Name: "Example Municipal"}, true, nil
		}
		return contract.Airport{}, false, nil
	})
	for _, tt := range []struct{ facility, label, fallback, want string }{
		{"CYOW", "GND", "Ground", "Ottawa Ground"},
		// The codes a dataset built before navdata named positions still carries.
		{"CYOW", "DLV", "Clearance", "Ottawa Clearance"},
		{"CYOW", "CLD", "Clearance", "Ottawa Clearance"},
		{"CYOW", "CLR", "Clearance", "Ottawa Clearance"},
		{"CYOW", "RDR", "Approach", "Ottawa Radar"},
		{"CYOW", "CNTR", "Center", "Ottawa Center"},
		// A name navdata built is said as it is.
		{"CYOW", "Ottawa Clearance", "Clearance", "Ottawa Clearance"},
		{"CYOW", "CYOW_TWR", "Tower", "Ottawa Tower"},
		{"CYOW", "OTTAWA GND", "Ground", "OTTAWA Ground"},
		{"CYOW", "Terminal Low Inner", "Approach", "Ottawa Terminal"},
		{"KABC", "TWR", "Tower", "Example Municipal Tower"},
		{"TEST", "TWR", "Tower", "Tower"},
		{"TEST", "", "Ground", "Ground"},
	} {
		station := contract.StationView{Facility: tt.facility, Name: tt.label}
		if got := contract.PilotStationName(t.Context(), station, airports, tt.fallback); got != tt.want {
			t.Errorf("%q at %v: got %q, want %q", tt.label, tt.facility, got, tt.want)
		}
	}
}
