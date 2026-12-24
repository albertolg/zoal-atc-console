package navdata_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// tuxtla is Tuxtla Gutiérrez as apt.dat has it: its one runway still 14/32, a
// taxiway onto it, a segment along it and a flow. The cycle's numbers are 15
// and 33.
const tuxtla = `I
1100 Generated

1   1491 0 0 MMTG Angel Albino Corzo
1302 icao_code MMTG
1302 datum_lat 16.561822222
1302 datum_lon -93.026080556
1302 country MEX Mexico
100 45.11 2 2 0.20 0 2 0  14 16.5713643 -93.0322355 0 0 3 0 0 1 32 16.5521767 -93.0199637 0 0 3 0 0 1
1054 118600 Tuxla RDO
1201 16.5530 -93.0180 both 1
1201 16.5526 -93.0188 both 2
1201 16.5522 -93.0199 both 3
1201 16.5540 -93.0211 both 4
1202 1 2 twoway taxiway_C A
1202 2 3 twoway taxiway_C A
1204 departure 14,32
1204 arrival 14,32
1202 3 4 twoway runway 14/32
1000 North
1110 32 000000 arrivals|departures heavy|jets|props 000000 000000 Calm
99
`

// tuxtlaCIFP is the field's own runway rows, as the cycle's file writes them.
const tuxtlaCIFP = `RWY:RW15 ,+0061,      ,01503, ,    , ,   ;N16341718,W093015605,0000;
RWY:RW33 ,-0061,      ,01508, ,ITGZ,1,   ;N16330799,W093011170,0000;
`

func end(ident string, latitude, longitude float64) contract.RunwayEnd {
	return contract.RunwayEnd{Ident: ident, LatitudeDeg: latitude, LongitudeDeg: longitude}
}

func strip(first, second contract.RunwayEnd) contract.Runway {
	return contract.Runway{Ends: []contract.RunwayEnd{first, second}}
}

func parsedTuxtla(t *testing.T) *navdata.Airport {
	t.Helper()
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(tuxtla, navdata.Source{Kind: navdata.KindAirports, Label: "global"}, airports)
	require.NotNil(t, airports["MMTG"])
	return airports["MMTG"]
}

// assertTuxtlaRenumbered is every place the field names its runway.
func assertTuxtlaRenumbered(t *testing.T, airport *navdata.Airport) {
	t.Helper()
	runway := airport.Surface.Runways[0]
	assert.Equal(t, "15/33", runway.Name())
	assert.Equal(t, "14", runway.Ends[0].Former)
	assert.Equal(t, "32", runway.Ends[1].Former)
	assert.InDelta(t, 16.5713643, runway.Ends[0].LatitudeDeg, 1e-9, "the pavement stays where the scenery drew it")

	var holds, along []string
	for _, node := range airport.Surface.Nodes {
		if node.Kind == contract.SurfaceRunwayHold {
			holds = append(holds, node.Runway)
		}
	}
	for _, edge := range airport.Surface.Edges {
		if edge.OnRunway {
			along = append(along, edge.Taxiway)
		}
	}
	assert.Equal(t, []string{"33"}, holds)
	assert.Equal(t, []string{"15/33"}, along)
	assert.Equal(t, "33", airport.Flows[0].Runways[0].Runway)
	assert.NoError(t, airport.Surface.Validate())
}

// N508SB was vectored for, and cleared for takeoff on, a runway three two that
// every chart of Tuxtla calls three three.
func TestARunwayTheCycleRenumberedTakesTheCyclesNumber(t *testing.T) {
	airport := parsedTuxtla(t)
	// The export lists the ends either way round.
	count := navdata.RenumberRunways(airport, []contract.Runway{
		strip(end("33", 16.552219391, -93.019920349), end("15", 16.571439743, -93.032234192)),
	})
	assert.Equal(t, 1, count)
	assertTuxtlaRenumbered(t, airport)
}

func TestOnlyARenumberingChangesARunwaysName(t *testing.T) {
	// Parallels 300 metres apart, east to west.
	north := func(first, second string) contract.Runway {
		return strip(end(first, 45.0027, -75.02), end(second, 45.0027, -74.98))
	}
	south := func(first, second string) contract.Runway {
		return strip(end(first, 45.0000, -75.02), end(second, 45.0000, -74.98))
	}
	crossing := func(first, second string) contract.Runway {
		return strip(end(first, 45.01, -75.0), end(second, 44.99, -75.0))
	}
	cases := []struct {
		name           string
		scenery, cycle []contract.Runway
		renumbered     int
		names          []string
	}{
		{name: "both parallels move together",
			scenery: []contract.Runway{north("08L", "26R"), south("08R", "26L")},
			cycle:   []contract.Runway{north("09L", "27R"), south("09R", "27L")},
			names:   []string{"09L/27R", "09R/27L"}, renumbered: 2},
		{name: "thirty-six becomes one",
			scenery: []contract.Runway{crossing("18", "36")}, cycle: []contract.Runway{crossing("19", "01")},
			names: []string{"19/01"}, renumbered: 1},
		{name: "a leading zero is not a change",
			scenery: []contract.Runway{south("9", "27")}, cycle: []contract.Runway{south("09", "27")},
			names: []string{"9/27"}},
		{name: "two numbers out is a disagreement",
			scenery: []contract.Runway{south("08", "26")}, cycle: []contract.Runway{south("10", "28")},
			names: []string{"08/26"}},
		{name: "a letter is a disagreement",
			scenery: []contract.Runway{south("08", "26")}, cycle: []contract.Runway{south("09L", "27R")},
			names: []string{"08/26"}},
		{name: "one parallel of two",
			scenery: []contract.Runway{north("08L", "26R"), south("08R", "26L")},
			cycle:   []contract.Runway{north("09L", "27R")},
			names:   []string{"08L/26R", "08R/26L"}},
		{name: "the new number is on another runway",
			scenery: []contract.Runway{north("08", "26"), south("09", "27")},
			cycle:   []contract.Runway{north("09", "27")},
			names:   []string{"08/26", "09/27"}},
		{name: "the old number is on another runway in the cycle",
			scenery: []contract.Runway{south("08", "26")},
			cycle:   []contract.Runway{south("09", "27"), north("08", "26")},
			names:   []string{"08/26"}},
		{name: "the parallel beside it",
			scenery: []contract.Runway{south("08", "26")}, cycle: []contract.Runway{north("09", "27")},
			names: []string{"08/26"}},
		{name: "nothing published",
			scenery: []contract.Runway{south("08", "26")}, names: []string{"08/26"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			airport := &navdata.Airport{ICAO: "CTST", Surface: contract.Surface{Runways: c.scenery}}
			assert.Equal(t, c.renumbered, navdata.RenumberRunways(airport, c.cycle))
			var names []string
			for _, runway := range airport.Surface.Runways {
				names = append(names, runway.Name())
				if c.renumbered == 0 {
					assert.Empty(t, runway.Ends[0].Former)
				}
			}
			assert.Equal(t, c.names, names)
		})
	}
}

func builtTuxtla(t *testing.T, root string) *navdata.Airport {
	t.Helper()
	store := newMemoryStore()
	result := build(t, root, store, "console-a")
	assert.Equal(t, 1, result.Manifest.Counts["renumbered_runways"])
	dataset, err := navdata.Open(context.Background(), store)
	require.NoError(t, err)
	airport, found, err := dataset.Airport(context.Background(), "MMTG")
	require.NoError(t, err)
	require.True(t, found)
	return airport
}

func TestABuildRenumbersFromTheExport(t *testing.T) {
	root := installation(t, tuxtla)
	path := filepath.Join(root, "Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite")
	cycleAirports(t, path, cycleAirport{"MMTG", 16.5618, -93.0260})
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	for _, statement := range []string{
		`CREATE TABLE runway (runway_id INTEGER PRIMARY KEY, airport_id INTEGER, primary_end_id INTEGER, secondary_end_id INTEGER)`,
		`CREATE TABLE runway_end (runway_end_id INTEGER PRIMARY KEY, name TEXT, laty REAL, lonx REAL)`,
		`INSERT INTO runway VALUES (1, 1, 10, 11)`,
		`INSERT INTO runway_end VALUES (10, '15', 16.571439743, -93.032234192), (11, '33', 16.552219391, -93.019920349)`,
	} {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	require.NoError(t, db.Close())
	assertTuxtlaRenumbered(t, builtTuxtla(t, root))
}

// An installation with no export still has the simulator's own CIFP files, and
// its procedures come from them, so the runway's number does too.
func TestABuildWithNoExportRenumbersFromCIFP(t *testing.T) {
	root := installation(t, tuxtla)
	directory := filepath.Join(root, "Custom Data", "CIFP")
	require.NoError(t, os.MkdirAll(directory, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "MMTG.dat"), []byte(tuxtlaCIFP), 0o600))
	assertTuxtlaRenumbered(t, builtTuxtla(t, root))
}

func TestCIFPRunwaysArePairedWithTheirPositions(t *testing.T) {
	runways := navdata.ParseRunways(strings.ReplaceAll(tuxtlaCIFP, "\n", "\r\n") +
		"RWY:RW05L,     ,      ,00100, ,    , ,   ;S33560000,E151100000,0000;\n" +
		"RWY:RW23R,     ,      ,00100, ,    , ,   ;S33550000,E151110000,0000;\n" +
		"RWY:RW09 ,     ,      ,00100, ,    , ,   ;N00000000,E000000000,0000;\n")
	require.Len(t, runways, 2, "09 has no 27")
	assert.Equal(t, "15/33", runways[0].Name())
	assert.InDelta(t, 16.571439, runways[0].Ends[0].LatitudeDeg, 1e-5)
	assert.InDelta(t, -93.032236, runways[0].Ends[0].LongitudeDeg, 1e-5)
	assert.Equal(t, "05L/23R", runways[1].Name())
	assert.InDelta(t, -33.933333, runways[1].Ends[0].LatitudeDeg, 1e-5)
}
