//go:build xplane

// The rename join against the simulator's own files: apt.dat and the
// Navigraph export the console builds from (#1302).
package navdata_test

import (
	"context"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestPalmBeachIsTheCyclesKDJT(t *testing.T) {
	root := liveInstallation(t)
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	published, err := navdata.ReadNavigraphAirports(context.Background(),
		filepath.Join(root, "Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite"))
	require.NoError(t, err)

	renames := navdata.RenamedAirports(published, airports)
	formers := make([]string, 0, len(renames))
	for former := range renames {
		formers = append(formers, former)
	}
	sort.Strings(formers)
	for _, former := range formers {
		airport := airports[former]
		t.Logf("%s -> %s  %s", former, renames[former], airport.Name)
	}
	assert.Equal(t, "KDJT", renames["KPBI"])

	navdata.RenameAirports(airports, renames)
	require.NotNil(t, airports["KDJT"])
	assert.Nil(t, airports["KPBI"])
	assert.Equal(t, []string{"KPBI"}, airports["KDJT"].Former)
	assert.Equal(t, "KPBI", airports["KDJT"].Surface.AirportID,
		"the diagram is the scenery's, and the cockpit finds the scenery by its identifier")
}
