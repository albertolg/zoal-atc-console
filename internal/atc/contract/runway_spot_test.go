package contract_test

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A line-up spot is its own key: not the pavement's, and not the other end's.
func TestALineUpSpotIsHeldApartFromItsRunway(t *testing.T) {
	spot := contract.RunwayHold{Facility: "klax", Runway: contract.LineUpSpot("runway 06R")}
	pavement := contract.RunwayHold{Facility: "KLAX", Runway: "06R/24L"}
	other := contract.RunwayHold{Facility: "KLAX", Runway: contract.LineUpSpot("24L")}
	if spot.Key() != "KLAX:@06R" {
		t.Fatalf("spot key %q", spot.Key())
	}
	if spot.Key() == pavement.Key() || spot.Key() == other.Key() {
		t.Fatalf("spot %q shares a key with %q or %q", spot.Key(), pavement.Key(), other.Key())
	}
	if contract.PavementName(contract.LineUpSpot("06R")) != contract.PavementName("@06R") {
		t.Fatal("a spot's name does not survive being named again")
	}
	if contract.LineUpSpot("") != "" || contract.PavementName("@") != "" {
		t.Fatal("a spot with no runway has a name")
	}
}
