//go:build xplane

package navdata_test

import (
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// The centres' sectors from the installation's own files: atc.dat's blocks,
// apt.dat's fields, and the centre frequency the Navigraph export lists at
// each field.
func TestCentresGetSectorsFromTheirFieldsCentreFrequencies(t *testing.T) {
	root := liveInstallation(t)

	facilities := navdata.ParseFacilities(readSource(t, root,
		"Custom Data", "1200 atc data", "Earth nav data", "atc.dat"))
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	navdata.ClaimChannels(facilities, airports)
	centres, err := navdata.ReadCentreChannels(t.Context(), filepath.Join(root,
		"Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite"))
	require.NoError(t, err)

	placed := navdata.PlaceSectors(facilities, airports, centres)
	require.Positive(t, placed)

	byID := map[string]navdata.Facility{}
	sectored := 0
	for _, facility := range facilities {
		if facility.Role != contract.RoleCenter {
			continue
		}
		// A US centre is filed twice, below FL180 and above it; the low
		// block is the one fields are under.
		if _, seen := byID[facility.FacilityID]; !seen || len(facility.Sectors) > 0 {
			byID[facility.FacilityID] = facility
		}
		if len(facility.Sectors) > 0 {
			sectored++
		}
	}
	t.Logf("%d fields placed as sectors across %d centres", placed, sectored)

	for _, ident := range []string{"KZDV", "CZYZ", "CZUL", "CZWG"} {
		facility, ok := byID[ident]
		require.True(t, ok, ident)
		channels := map[contract.FrequencyHz]int{}
		for _, field := range facility.Sectors {
			channels[field.FrequencyHz]++
		}
		var listed []string
		for channel, fields := range channels {
			listed = append(listed, facility.PositionID(channel)+"×"+itoa(fields))
		}
		sort.Strings(listed)
		t.Logf("%s: %d channels, %d sector positions, own channel %d: %v",
			ident, len(facility.Frequencies), len(channels), facility.Channel(), listed)
		assert.NotEmpty(t, channels, ident)
	}

	denver := byID["KZDV"]
	id, channel := denver.PositionAt(40.48, -107.22, 12000)
	t.Logf("over Hayden at 12,000: %s on %d", id, channel)
	assert.Equal(t, "KZDV_CTR_120475", id, "Hayden publishes Denver Center on 120.475")
	id, _ = denver.PositionAt(37.2, -102.2, 12000)
	t.Logf("far south-east of Denver's fields at 12,000: %s", id)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for ; n > 0; n /= 10 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
	}
	return string(digits)
}
