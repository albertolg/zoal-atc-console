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

// cycleAirport is one row of the export's airport table.
type cycleAirport struct {
	ident        string
	latitudeDeg  float64
	longitudeDeg float64
}

// cycleAirports writes the export's airport table with reference points, and
// its communications table, the way the cycle publishes Palm Beach after the
// rename (#1302).
func cycleAirports(t *testing.T, path string, rows ...cycleAirport) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	for _, statement := range []string{
		`CREATE TABLE airport (airport_id INTEGER PRIMARY KEY, ident TEXT, laty REAL, lonx REAL)`,
		`CREATE TABLE com (com_id INTEGER PRIMARY KEY, airport_id INTEGER, type TEXT, frequency INTEGER, name TEXT)`,
	} {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	for _, row := range rows {
		_, err := db.Exec(`INSERT INTO airport (ident, laty, lonx) VALUES (?, ?, ?)`, row.ident, row.latitudeDeg, row.longitudeDeg)
		require.NoError(t, err)
	}
}

func readCycle(t *testing.T, rows ...cycleAirport) []navdata.NavigraphAirport {
	t.Helper()
	path := filepath.Join(t.TempDir(), "little_navmap_navigraph.sqlite")
	cycleAirports(t, path, rows...)
	published, err := navdata.ReadNavigraphAirports(context.Background(), path)
	require.NoError(t, err)
	return published
}

func sceneryField(icao string, latitude, longitude float64, runway bool) *navdata.Airport {
	airport := &navdata.Airport{ICAO: icao, LatitudeDeg: latitude, LongitudeDeg: longitude}
	if runway {
		airport.Surface.Runways = []contract.Runway{{}}
	}
	return airport
}

func TestAFieldTheCycleRenamedTakesTheCyclesIdentifier(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"KPBI": sceneryField("KPBI", 26.683166667, -80.095589, true),
		"KMIA": sceneryField("KMIA", 25.7932, -80.2906, true),
	}
	published := readCycle(t, cycleAirport{"KDJT", 26.6831607818604, -80.095588684082}, cycleAirport{"KMIA", 25.7932, -80.2906})

	renames := navdata.RenamedAirports(published, airports)
	assert.Equal(t, map[string]string{"KPBI": "KDJT"}, renames)

	navdata.RenameAirports(airports, renames)
	require.NotNil(t, airports["KDJT"])
	assert.Nil(t, airports["KPBI"])
	assert.Equal(t, "KDJT", airports["KDJT"].ICAO)
	assert.Equal(t, []string{"KPBI"}, airports["KDJT"].Former)
}

func TestOnlyAnUnambiguousPairIsARename(t *testing.T) {
	cases := []struct {
		name     string
		airports map[string]*navdata.Airport
		cycle    []cycleAirport
	}{
		{
			// Jiayuguan is ZLJQ in the scenery and ZL02 in the export: the
			// code everybody else uses is the scenery's.
			name:     "the cycle's identifier is a local code",
			airports: map[string]*navdata.Airport{"ZLJQ": sceneryField("ZLJQ", 39.857, 98.341, true)},
			cycle:    []cycleAirport{{"ZL02", 39.857, 98.341}},
		},
		{
			name:     "the scenery's identifier is still in the cycle",
			airports: map[string]*navdata.Airport{"KPBI": sceneryField("KPBI", 26.683, -80.096, true)},
			cycle:    []cycleAirport{{"KPBI", 26.683, -80.096}, {"KDJT", 26.683, -80.096}},
		},
		{
			name:     "a heliport beside a new airport",
			airports: map[string]*navdata.Airport{"FL99": sceneryField("FL99", 26.683, -80.096, false)},
			cycle:    []cycleAirport{{"KDJT", 26.683, -80.096}},
		},
		{
			name:     "too far apart to be one field",
			airports: map[string]*navdata.Airport{"KPBI": sceneryField("KPBI", 26.683, -80.096, true)},
			cycle:    []cycleAirport{{"KDJT", 26.70, -80.096}},
		},
		{
			name: "two scenery fields for one cycle field",
			airports: map[string]*navdata.Airport{
				"KPBI": sceneryField("KPBI", 26.683, -80.096, true),
				"KPBX": sceneryField("KPBX", 26.684, -80.096, true),
			},
			cycle: []cycleAirport{{"KDJT", 26.683, -80.096}},
		},
		{
			name:     "two cycle fields for one scenery field, one of them a local code",
			airports: map[string]*navdata.Airport{"KPBI": sceneryField("KPBI", 26.683, -80.096, true)},
			cycle:    []cycleAirport{{"KDJT", 26.683, -80.096}, {"FL01", 26.684, -80.096}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Empty(t, navdata.RenamedAirports(readCycle(t, c.cycle...), c.airports))
		})
	}
}

// The whole build: the scenery's Palm Beach, the cycle's KDJT and the TRACON
// atc.dat files under KDJT. The field, its positions and the TRACON are one
// facility, and the simulator's KPBI still finds it.
func TestARenamedFieldIsOneFacilityAndTheSceneryNameStillFindsIt(t *testing.T) {
	palmBeach := strings.NewReplacer(
		"CTST Test Field", "KPBI Palm Beach Intl", "icao_code CTST", "icao_code KPBI",
		"datum_lat 45.0", "datum_lat 26.683166667", "datum_lon -75.0", "datum_lon -80.095589",
	).Replace(smallField)
	root := installation(t, palmBeach)
	cycleAirports(t, filepath.Join(root, "Custom Data", "little_navmap_db", "little_navmap_navigraph.sqlite"),
		cycleAirport{"KDJT", 26.6831607818604, -80.095588684082})

	store := newMemoryStore()
	result := build(t, root, store, "console-a")
	assert.Equal(t, 1, result.Manifest.Counts["renamed_airports"])

	ctx := context.Background()
	dataset, err := navdata.Open(ctx, store)
	require.NoError(t, err)

	airport, found, err := dataset.Airport(ctx, "KDJT")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KDJT", airport.ICAO)
	assert.Equal(t, "KPBI", airport.Surface.AirportID,
		"the diagram is the scenery's, and the cockpit finds the scenery to light by its identifier")

	byScenery, found, err := dataset.Airport(ctx, "kpbi")
	require.NoError(t, err)
	require.True(t, found, "an aircraft parked there reports the scenery's identifier")
	assert.Equal(t, "KDJT", byScenery.ICAO)

	current, err := dataset.CurrentAirport(ctx, "KPBI")
	require.NoError(t, err)
	assert.Equal(t, "KDJT", current)
	current, err = dataset.CurrentAirport(ctx, "CYOW")
	require.NoError(t, err)
	assert.Equal(t, "CYOW", current, "an identifier the dataset does not know is left as it is")

	stations, err := dataset.PublishedStations(ctx, "KPBI")
	require.NoError(t, err)
	require.NotEmpty(t, stations)
	for _, station := range stations {
		assert.Equal(t, "KDJT", station.Airport)
		assert.True(t, strings.HasPrefix(station.ID(), "KDJT_"), station.ID())
	}
}
