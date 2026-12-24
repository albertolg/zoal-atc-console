//go:build xplane

package navdata_test

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The names positions are called by, from the installation's own apt.dat and
// Navigraph export. On 22 November a pilot pressing the button to call
// Ottawa's delivery was heard to say "DLV".
func TestPositionsAreCalledByTheirSpokenNames(t *testing.T) {
	root := liveInstallation(t)
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	require.NotEmpty(t, airports)
	calls, err := navdata.ReadCallNames(context.Background(),
		filepath.Join(root, "Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite"))
	require.NoError(t, err, "this suite reads the Navigraph export too")
	navdata.NameFrequencies(airports, calls)

	spoken := func(icao string) map[string]string {
		out := map[string]string{}
		for _, frequency := range airports[icao].Frequencies {
			if frequency.Spoken != "" {
				out[frequency.Name] = frequency.Spoken
			}
		}
		return out
	}
	for _, icao := range []string{"CYOW", "CYYZ", "KJFK", "KSFO", "EGLL"} {
		names := spoken(icao)
		labels := make([]string, 0, len(names))
		for label := range names {
			labels = append(labels, label)
		}
		sort.Strings(labels)
		for _, label := range labels {
			t.Logf("%s  %-22q -> %s", icao, label, names[label])
		}
	}

	assert.Equal(t, "Ottawa Clearance", spoken("CYOW")["DLV"])
	assert.Equal(t, "Ottawa Ground", spoken("CYOW")["GND"])
	assert.Equal(t, "Toronto Ground South", spoken("CYYZ")["Ground South"])
	assert.Equal(t, "Kennedy Ground", spoken("KJFK")["KENNEDY GND"])
	assert.Equal(t, "Kennedy Clearance", spoken("KJFK")["CLNC DEL"])
	assert.Equal(t, "Heathrow Delivery", spoken("EGLL")["Heathrow Delivery"])
	assert.Equal(t, "Toronto Ground Center", spoken("CYYZ")["Ground Center"])
	for _, frequency := range airports["KDLF"].Frequencies {
		if frequency.Name == "DEL RIO APP" {
			assert.Equal(t, navdata.ServiceApproach, frequency.Service, "Del Rio's approach, not a delivery")
			assert.Equal(t, "Del Rio Approach", frequency.Spoken)
		}
	}

	// Across every field, no controller is called by a bare code any more.
	var bare []string
	for icao, airport := range airports {
		for _, frequency := range airport.Frequencies {
			if frequency.Spoken == "" {
				continue
			}
			for _, word := range strings.Fields(frequency.Spoken) {
				switch strings.ToUpper(word) {
				// Not DEL, which is the "del" of Mar del Plata as often.
				case "DLV", "CLD", "CLR", "CLNC", "GND", "TWR", "APP", "DEP", "ARR",
					"RDR", "CNTR", "CTR", "APRT", "TML":
					bare = append(bare, icao+" "+frequency.Name+" -> "+frequency.Spoken)
				}
			}
		}
	}
	sort.Strings(bare)
	if len(bare) > 20 {
		bare = bare[:20]
	}
	assert.Empty(t, bare, "a controller is still called by a code")
}
