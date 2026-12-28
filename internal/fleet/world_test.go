package fleet

import (
	"bytes"
	"compress/zlib"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The published world the fleet's tests fly in: two fields two degrees of
// longitude apart, WEST with every position and four stands, EAST with a
// tower alone and no stand, and one centre over both from the ground up.
const (
	worldAirports = `I
1100 Generated

1    100 0 0 WEST West Field
1302 icao_code WEST
1302 datum_lat 45.0
1302 datum_lon -75.0
100 45.72 1 0 0.25 0 3 0  07 45.0000 -75.0100 0 0 3 0 0 0 25 45.0000 -74.9900 0 0 3 0 0 0
1052 121300 Clearance Delivery
1053 121900 GND
1054 118800 TWR
1201 45.0020 -75.0120 both 1
1201 45.0006 -75.0110 both 2
1201 45.0000 -75.0090 both 3
1201 44.9994 -75.0070 both 4
1202 1 2 twoway taxiway_C A
1202 2 3 twoway taxiway_C A
1204 departure 07,25
1204 arrival 07,25
1202 3 4 twoway taxiway_C A
1300 45.0025 -75.0125 90 gate jets Gate 1
1301 C airline
1300 45.0035 -75.0125 90 gate jets Gate 2
1301 C airline
1300 45.0045 -75.0125 90 gate jets Gate 3
1301 C airline
1300 45.0065 -75.0125 90 gate heavy Gate 4
1301 E airline

1    200 0 0 EAST East Field
1302 icao_code EAST
1302 datum_lat 45.0
1302 datum_lon -73.0
100 45.72 1 0 0.25 0 3 0  07 45.0000 -73.0100 0 0 3 0 0 0 25 45.0000 -72.9900 0 0 3 0 0 0
1054 119100 TWR
99
`
	worldFacilities = `A
1000
ATCFILE

CONTROLLER
NAME MIDDLE
FACILITY_ID MIDL
ROLE ctr
FREQ 13245
AIRSPACE_POLYGON_BEGIN     0 60000
POINT 48.000000 -78.000000
POINT 48.000000 -70.000000
POINT 42.000000 -70.000000
POINT 42.000000 -78.000000
AIRSPACE_POLYGON_END
CONTROLLER_END
99
`
	worldFixes = `I
1200 Version - data cycle 2608

 45.100000000  -74.500000000  ALPHA ENRT CY 2115159 enroute
 45.100000000  -73.500000000  BRAVO ENRT CY 2115159 enroute
99
`
	worldCentre contract.FrequencyHz = 132_450_000
)

var (
	worldWest = motion.At(45, -75)
	worldEast = motion.At(45, -73)
)

// worldRedis is a client on an isolated namespace of the tests' own Redis.
func worldRedis(t *testing.T) *redisstore.Client {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// worldData is that published world, built the way the console builds a real
// installation and stored under client.
func worldData(t *testing.T, client *redisstore.Client) published {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	}
	write("Global Scenery/Global Airports/Earth nav data/apt.dat", worldAirports)
	write("Custom Data/cycle.json", `{"cycle":"2608","revision":"1","name":"X-Plane 12"}`)
	write("Custom Data/earth_fix.dat", worldFixes)
	write("Custom Data/1200 atc data/Earth nav data/atc.dat", worldFacilities)

	return installed(t, client, root)
}

// installed is the data built from a simulator installed at root.
func installed(t *testing.T, client *redisstore.Client, root string) published {
	t.Helper()
	store := redisstore.NewNavdataStore(client, 0, 0)
	builder, err := navdata.NewBuilder(store, "test", slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	_, err = builder.Ensure(t.Context(), root)
	require.NoError(t, err)
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)
	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{})
	require.NoError(t, err)
	return published{dataset: dataset, directory: directory}
}

// worldFlight is one flight of a test's timetable. Takeoff is a time of day;
// its track is the points given, [seconds after take-off, latitude, longitude,
// altitude, groundspeed, track, vertical speed, selected altitude], filed
// under the cells they are in.
type worldFlight struct {
	timetable.Flight
	Track [][]any
}

// worldTimetable is a timetable recorded on one day, which is flown on every
// date.
func worldTimetable(t *testing.T, flights ...worldFlight) *timetable.Timetable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "timetable.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { require.NoError(t, db.Close()) }()
	exec := func(query string, args ...any) {
		_, err := db.Exec(query, args...)
		require.NoError(t, err)
	}
	exec(timetable.Schema)
	const recorded = "2026-11-25"
	for k, v := range map[string]string{"schema": "2", "source_days": recorded, "built_at": "2026-11-26T12:00:00Z",
		"source_db": "flights.sqlite", "flights": "1", "content_sha256": "abc123"} {
		exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, k, v)
	}
	date, err := time.Parse(time.DateOnly, recorded)
	require.NoError(t, err)
	for _, f := range flights {
		takeoff := int64(f.Takeoff / time.Second)
		hex := fmt.Sprintf("%06x", 0xc00000+f.ID) // each its own aircraft, unless it says whose it is
		if f.ModeS != 0 {
			hex = fmt.Sprintf("%06x", f.ModeS)
		} else if f.Registration != "" {
			hex = ""
		}
		exec(`INSERT INTO flights (id, callsign, operator, icao_type, registration, hex, origin, destination, takeoff_at, takeoff_s,
			duration_s, source_day, cruise_ft, departure_runway, arrival_runway, sid, star, route)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			f.ID, f.Callsign, f.Operator, f.ICAOType, f.Registration, hex, f.Origin, f.Destination, date.Unix()+takeoff, takeoff,
			int64(f.Duration/time.Second), recorded, f.CruiseFt, f.DepartureRunway, f.ArrivalRunway, f.SID, f.STAR, f.Route)
		if f.Track == nil {
			continue
		}
		raw, err := json.Marshal(f.Track)
		require.NoError(t, err)
		var packed bytes.Buffer
		w := zlib.NewWriter(&packed)
		_, err = w.Write(raw)
		require.NoError(t, err)
		require.NoError(t, w.Close())
		exec(`INSERT INTO tracks (flight_id, points_zjson) VALUES (?, ?)`, f.ID, packed.Bytes())
		cells := map[string]bool{}
		for _, p := range f.Track {
			cell := timetable.CellOf(p[1].(float64), p[2].(float64))
			cells[cell.String()] = true
		}
		for cell := range cells {
			exec(`INSERT INTO flight_cells (cell, flight_id) VALUES (?, ?)`, cell, f.ID)
		}
	}
	day, err := timetable.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = day.Close() })
	return day
}

// TestTheWorldOfTheFleetsTestsIsWhatItSays checks the fixture against the
// readers the fleet uses, so a test that finds nothing in it has found a
// fault in the fleet.
func TestTheWorldOfTheFleetsTestsIsWhatItSays(t *testing.T) {
	data := worldData(t, worldRedis(t))
	west, found, err := data.dataset.Airport(t.Context(), "WEST")
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, west.Stands, 4)
	stations, err := data.directory.At(t.Context(), "WEST")
	require.NoError(t, err)
	require.Equal(t, contract.FrequencyHz(121_300_000), firstOf(stations, contract.RoleDelivery))
	facility, found, err := data.dataset.ControllingFacility(t.Context(), 45, -74, 20000)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, worldCentre, facility.Channel())
	_, found, err = data.dataset.Fix(t.Context(), "ALPHA", 45, -75)
	require.NoError(t, err)
	require.True(t, found)

	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	day := worldTimetable(t, worldFlight{
		ID: 1, Callsign: "ACA451", ICAOType: "BCS3", Origin: "WEST", Destination: "EAST",
		Takeoff: 11*time.Hour + 50*time.Minute, Duration: time.Hour, CruiseFt: 21000,
		Track: [][]any{{0, 45.0, -75.0, 500, 140, 90, 1500, 21000}, {3600, 45.0, -73.0, 500, 140, 90, -700, 3000}},
	})
	airborne, err := day.Airborne(t.Context(), at, timetable.CellsWithin(45, -75, 30))
	require.NoError(t, err)
	require.Len(t, airborne, 1)
	leaving, err := day.Departing(t.Context(), "WEST", at.Add(-time.Hour), at)
	require.NoError(t, err)
	require.Len(t, leaving, 1)
}
