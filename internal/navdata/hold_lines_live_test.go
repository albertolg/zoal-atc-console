//go:build xplane

// The hold lines added to the simulator's own fields (#1589).
package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestHoldLinesAddedOverEveryField(t *testing.T) {
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, liveInstallation(t),
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)

	count, fields, lines := map[string]int{}, map[string]bool{}, map[string][]contract.SurfaceNode{}
	for icao, airport := range airports {
		if len(airport.Surface.Nodes) > 0 {
			assert.NoError(t, airport.Surface.Validate())
		}
		for _, line := range addedLines(airport) {
			count[line.HoldSource]++
			fields[icao], lines[icao] = true, append(lines[icao], line)
		}
	}
	t.Logf("lines added: %v, at %d fields", count, len(fields))
	assert.NotEmpty(t, fields)

	// The runways #1589 named. Sioux Falls's and Bagotville's are crossed where
	// they meet another runway, which one line covers; Montreal's 10/28 is
	// closed; Los Angeles has every line. Miami's would move its departures.
	for _, icao := range []string{"KFSD", "CYBG", "CYUL", "KLAX", "KMIA"} {
		assert.Empty(t, lines[icao], icao)
	}
	assert.Len(t, lines["KORD"], 4, "Xray between 4L and 27L, and two ways off 4R/22L")
}
