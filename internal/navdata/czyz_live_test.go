//go:build xplane

// The channel join against the simulator's own files.
//
// This is the case that produced the finding, run on real data rather than on a
// fixture: `atc.dat`'s Toronto Centre block and every airport `apt.dat`
// publishes inside it. The fixture tests next door prove the rule; this proves
// the rule answers the live question.
//
// It has a tag of its own rather than borrowing the `model` one, because what
// it needs is not a provider: it reads a real X-Plane installation, which
// `make gate` must not require. That is the same shape as `make test-plugin`,
// which needs the aircraft plugin's source and is tagged for it.
package navdata_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func liveInstallation(t *testing.T) string {
	t.Helper()
	root := os.Getenv("ZOAL_ATC_XPLANE")
	if root == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		root = filepath.Join(home, "X-Plane 12")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("this suite reads a real X-Plane installation:\n  %v\n\n"+
			"Point at one with ZOAL_ATC_XPLANE.", err)
	}
	return root
}

func readSource(t *testing.T, root string, parts ...string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
	require.NoError(t, err)
	return string(body)
}

// Toronto Centre, from the installation's own two files.
func TestTorontoCentreIsNotHandedHamiltonsTerminalFrequency(t *testing.T) {
	root := liveInstallation(t)

	facilities := navdata.ParseFacilities(readSource(t, root,
		"Custom Data", "1200 atc data", "Earth nav data", "atc.dat"))
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	require.NotEmpty(t, airports)

	var czyz *navdata.Facility
	for index := range facilities {
		if facilities[index].FacilityID == "CZYZ" && facilities[index].Role == contract.RoleCenter {
			czyz = &facilities[index]
			break
		}
	}
	require.NotNil(t, czyz, "the installation publishes a Toronto centre")
	require.Greater(t, len(czyz.Frequencies), 20, "and a great many channels for it")

	first := czyz.Frequencies[0]
	t.Logf("CZYZ publishes %d channels, the first being %d", len(czyz.Frequencies), first)
	require.Equal(t, contract.FrequencyHz(119700000), first,
		"the channel the live flight was handed")

	navdata.ClaimChannels(facilities, airports)

	t.Logf("claimed by another position inside CZYZ: %v", czyz.ClaimedElsewhere)
	assert.Contains(t, czyz.ClaimedElsewhere, contract.FrequencyHz(119700000),
		"Hamilton publishes it as Toronto Terminal, thirty-three miles inside this airspace")

	chosen := czyz.Channel()
	t.Logf("named instead: %d", chosen)
	assert.NotEqual(t, first, chosen, "not the terminal's channel any more")
	assert.Contains(t, czyz.Frequencies, chosen, "and still one the file lists for this centre")
}

// Montreal Centre lists 118.9, and CYUL publishes it as MONTREAL ARR. A pilot
// calling Montreal Arrival on it was answered by the centre, so the claim has
// to say whose it is.
func TestMontrealCentresArrivalChannelIsClaimedByTrudeau(t *testing.T) {
	root := liveInstallation(t)
	facilities := navdata.ParseFacilities(readSource(t, root,
		"Custom Data", "1200 atc data", "Earth nav data", "atc.dat"))
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	navdata.ClaimChannels(facilities, airports)

	var czul *navdata.Facility
	for index := range facilities {
		if facilities[index].FacilityID == "CZUL" && facilities[index].Role == contract.RoleCenter {
			czul = &facilities[index]
			break
		}
	}
	require.NotNil(t, czul)
	require.Contains(t, czul.Frequencies, contract.FrequencyHz(118900000))
	assert.Equal(t, "CYUL", czul.ClaimedBy[118900000], "Trudeau publishes it as its arrival position")
}

// Climbing out of Pearson 18 miles north-west at 11,500 feet, ACA122 was sent
// by Toronto Center to Billy Bishop Approach and back, over and over: both
// fields owned the same ring of Toronto's Class C. The sky there is Pearson's.
func TestTorontosTerminalRingIsPearsonsNotBillyBishops(t *testing.T) {
	root := liveInstallation(t)
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	published := navdata.ParseControlledAirspace(readSource(t, root,
		"Custom Data", "airspaces", "airspace.txt"))

	facilities := navdata.TerminalFacilities(airports, published)
	owners := map[string]bool{}
	fields := map[string]bool{}
	for _, facility := range facilities {
		fields[facility.ICAO] = true
		if facility.Covers(43.9336, -79.9125, 11555) {
			owners[facility.ICAO] = true
		}
	}
	t.Logf("%d fields publish terminal airspace; over ACA122: %v", len(fields), owners)
	assert.True(t, owners["CYYZ"], "Pearson's")
	assert.False(t, owners["CYTZ"], "not Billy Bishop's")
}
