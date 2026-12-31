package navdata_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// littleNavmap writes the two tables the export is read from, with Noi Bai's
// communications as Navigraph publishes them and Toronto's ground.
func littleNavmap(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "little_navmap_navigraph.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	for _, statement := range []string{
		`CREATE TABLE airport (airport_id INTEGER PRIMARY KEY, ident TEXT)`,
		`CREATE TABLE com (com_id INTEGER PRIMARY KEY, airport_id INTEGER, type TEXT, frequency INTEGER, name TEXT)`,
		`INSERT INTO airport VALUES (1, 'VVNB'), (2, 'CYYZ')`,
		`INSERT INTO com (airport_id, type, frequency, name) VALUES
			(1, 'G', 121650, 'NOI BAI'), (1, 'G', 121900, 'NOI BAI'),
			(1, 'T', 118400, 'NOI BAI'), (1, 'A', 126570, 'NOI BAI'),
			(1, 'ATIS', 127000, ''), (1, 'C', 125220, 'NOI BAI'),
			(2, 'G', 121900, 'TORONTO')`,
	} {
		_, err := db.Exec(statement)
		require.NoError(t, err)
	}
	return path
}

// Hanoi publishes no Ground in apt.dat and Navigraph publishes two: they are
// added. What apt.dat already has is left as it is, and ATIS is no position.
func TestNavigraphFillsTheServicesAFieldDoesNotPublish(t *testing.T) {
	airports := map[string]*navdata.Airport{
		"VVNB": {ICAO: "VVNB", Frequencies: []navdata.Frequency{
			{Service: navdata.ServiceTower, Hz: 118400000, Name: "TWR"},
			{Service: navdata.ServiceDelivery, Hz: 119250000, Name: "DEL"},
		}},
		"CYYZ": {ICAO: "CYYZ", Frequencies: []navdata.Frequency{
			{Service: navdata.ServiceGround, Hz: 121650000, Name: "Ground North"},
		}},
	}
	added, err := navdata.SupplementFrequencies(context.Background(), littleNavmap(t), airports)
	require.NoError(t, err)

	byService := map[navdata.Service][]contract.FrequencyHz{}
	for _, frequency := range airports["VVNB"].Frequencies {
		byService[frequency.Service] = append(byService[frequency.Service], frequency.Hz)
	}
	assert.Equal(t, []contract.FrequencyHz{121650000, 121900000}, byService[navdata.ServiceGround])
	assert.Equal(t, []contract.FrequencyHz{126575000}, byService[navdata.ServiceApproach],
		"the export's 126570 is the 25 kHz channel 126.575")
	assert.Equal(t, []contract.FrequencyHz{118400000}, byService[navdata.ServiceTower], "apt.dat's own tower kept, not doubled")
	assert.Equal(t, []contract.FrequencyHz{119250000}, byService[navdata.ServiceDelivery], "apt.dat's own delivery kept")
	require.Len(t, airports["CYYZ"].Frequencies, 1, "Toronto's named ground sectors are its own")
	assert.Equal(t, 3, added)
}

// The services are collected in a map. Listed in its order, two builds of the
// same files stored different bytes (#1413).
func TestAddedServicesAreAlwaysListedInOneOrder(t *testing.T) {
	path := littleNavmap(t)
	for range 20 {
		airports := map[string]*navdata.Airport{"VVNB": {ICAO: "VVNB"}}
		_, err := navdata.SupplementFrequencies(context.Background(), path, airports)
		require.NoError(t, err)

		var listed []navdata.Service
		for _, frequency := range airports["VVNB"].Frequencies {
			listed = append(listed, frequency.Service)
		}
		require.Equal(t, []navdata.Service{navdata.ServiceDelivery, navdata.ServiceGround, navdata.ServiceGround,
			navdata.ServiceTower, navdata.ServiceApproach}, listed)
	}
}
