package transcription

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The plan AC21 filed from Toronto to Montreal, whose SID and STAR the generic
// prompt heard as "Delta Echo Delta Kilo India 5" and "HA BBS7".
func TestTheFiledRouteIsSaidAsProcedures(t *testing.T) {
	plan := flightplan.Plan{
		Origin: "CYYZ", Destination: "CYUL", Route: "DEDKI5 MIGLO/N0450F330 DCT HABBS7",
		Fixes: []flightplan.Fix{{Ident: "DEDKI"}, {Ident: "MIGLO"}, {Ident: "HABBS"}, {Ident: "CYUL"}},
	}
	airports := map[string]*navdata.Airport{
		"CYYZ": {Procedures: []contract.Procedure{{Kind: contract.ProcedureSID, Ident: "DEDKI5"}}},
		"CYUL": {Procedures: []contract.Procedure{{Kind: contract.ProcedureSTAR, Ident: "HABBS7"}}},
	}
	assert.Equal(t, []string{
		"DEDKI5 departure", "MIGLO", "HABBS7 arrival", "DEDKI", "MIGLO", "HABBS",
	}, filedRoute(plan, airports))
}

// A field the dataset does not know still has its route said, as filed.
func TestAnUnknownFieldsRouteIsSaidAsFiled(t *testing.T) {
	plan := flightplan.Plan{Origin: "ZZZZ", Destination: "YYYY", Route: "ABC1 DEF"}
	assert.Equal(t, []string{"ABC1", "DEF"}, filedRoute(plan, nil))
}

func TestAChannelIsWrittenTheWayItIsHeard(t *testing.T) {
	for hz, want := range map[contract.FrequencyHz]string{
		121_900_000: "121.9", 118_350_000: "118.35", 128_175_000: "128.175", 0: "",
	} {
		assert.Equal(t, want, spokenMHz(hz))
	}
}

// KMIA publishes its delivery as "CLNC DEL", and in whisper's prompt that
// turned "cleared to land" into "CLNC". Shorthand is said as the position is.
func TestAStationInShorthandIsPromptedAsItIsSaid(t *testing.T) {
	for name, want := range map[string]struct {
		station contract.StationView
		said    string
	}{
		"delivery":   {contract.StationView{Name: "CLNC DEL", Role: contract.RoleDelivery}, "Clearance Delivery"},
		"tower":      {contract.StationView{Name: "TWR", Role: contract.RoleTower}, "Tower"},
		"words kept": {contract.StationView{Name: "Ground South", Role: contract.RoleGround}, "Ground South"},
		"unnamed":    {contract.StationView{Role: contract.RoleApproach}, "Approach"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := spokenStation(want.station); got != want.said {
				t.Fatalf("spokenStation(%q) = %q, want %q", want.station.Name, got, want.said)
			}
		})
	}
}
