//go:build xplane

// Runways the cycle has renumbered and apt.dat has not, in the simulator's own
// files.
package navdata_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestTuxtlasRunwayIsTheCyclesFifteenThirtyThree(t *testing.T) {
	root := liveInstallation(t)
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(readSource(t, root,
		"Global Scenery", "Global Airports", "Earth nav data", "apt.dat"),
		navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	export := filepath.Join(root, "Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite")
	// As the build does it: the renamed fields take the cycle's identifier first.
	fieldsPublished, err := navdata.ReadNavigraphAirports(context.Background(), export)
	require.NoError(t, err)
	navdata.RenameAirports(airports, navdata.RenamedAirports(fieldsPublished, airports))
	published, err := navdata.ReadNavigraphRunways(context.Background(), export)
	require.NoError(t, err)
	localizers, err := navdata.ReadNavigraphLocalizers(context.Background(), export)
	require.NoError(t, err)

	// orphaned counts localizers no runway at their field answers to.
	orphaned := func() int {
		count := 0
		for icao, list := range localizers {
			airport := airports[icao]
			if airport == nil {
				continue
			}
			for _, localizer := range list {
				if _, found := airport.Surface.FindRunway(localizer.Runway); !found {
					count++
				}
			}
		}
		return count
	}
	before, runways, fields := orphaned(), 0, 0
	for icao, list := range published {
		airport := airports[icao]
		if airport == nil {
			continue
		}
		if count := navdata.RenumberRunways(airport, list); count > 0 {
			runways, fields = runways+count, fields+1
			names := map[string]bool{}
			for _, runway := range airport.Surface.Runways {
				for _, end := range runway.Ends {
					name := contract.NormalizeRunway(end.Ident)
					assert.False(t, names[name], "%s has two runways called %s", icao, name)
					names[name] = true
				}
			}
			for _, runway := range airport.Surface.Runways {
				for _, end := range runway.Ends {
					assert.False(t, end.Former != "" && names[contract.NormalizeRunway(end.Former)],
						"%s: %s was a name another runway has", icao, end.Former)
				}
			}
			if len(airport.Surface.Nodes) > 0 {
				assert.NoError(t, airport.Surface.Validate(), icao)
			}
		}
	}
	after := orphaned()
	t.Logf("%d runways at %d airports renumbered; localizers with no runway %d before, %d after", runways, fields, before, after)
	assert.Greater(t, runways, 500)
	assert.Less(t, after, before)

	for icao, name := range map[string]string{"MMTG": "15/33", "EINN": "05/23", "EDDW": "08/26", "LIRN": "05/23"} {
		require.NotNil(t, airports[icao], icao)
		_, found := airports[icao].Surface.FindRunway(name)
		assert.True(t, found, "%s %s: has %v", icao, name, airports[icao].Surface.Runways)
	}
}

// The CIFP files the simulator ships say the same of Tuxtla, for an
// installation with no export.
func TestTuxtlasCIFPSaysTheSame(t *testing.T) {
	root := liveInstallation(t)
	runways := navdata.ParseRunways(readSource(t, root, "Resources", "default data", "CIFP", "MMTG.dat"))
	require.Len(t, runways, 1)
	assert.Equal(t, "15/33", runways[0].Name())
}
