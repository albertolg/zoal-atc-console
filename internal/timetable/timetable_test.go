package timetable_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

type row struct {
	id                          int64
	callsign, operator, icao    string
	hex, origin, destination    string
	takeoffS, durationS, cruise int
	points                      [][]any
	cells                       []string
	// recorded is the UTC date the flight took off on; "" is 2026-11-25,
	// a Wednesday.
	recorded string
}

// wednesday is midnight UTC of the day the fixture was recorded on.
var wednesday = time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)

func zjson(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, err = w.Write(raw)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return buf.Bytes()
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func build(t *testing.T, schema string, rows []row) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "timetable.sqlite")
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = db.Exec(timetable.Schema)
	require.NoError(t, err)
	for k, v := range map[string]string{"schema": schema, "source_days": "2026-11-25,2026-11-26",
		"built_at": "2026-11-26T12:00:00Z", "source_db": "flights.sqlite", "flights": "4", "content_sha256": "abc123"} {
		_, err = db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, k, v)
		require.NoError(t, err)
	}
	for _, r := range rows {
		var cruise any
		if r.cruise > 0 {
			cruise = r.cruise
		}
		recorded := r.recorded
		if recorded == "" {
			recorded = "2026-11-25"
		}
		date, err := time.Parse("2006-01-02", recorded)
		require.NoError(t, err)
		_, err = db.Exec(`INSERT INTO flights (id, callsign, operator, icao_type, registration, hex, origin, destination,
			takeoff_at, takeoff_s, duration_s, source_day, cruise_ft, sid, route) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.id, r.callsign, nullable(r.operator), nullable(r.icao), nil, r.hex, r.origin, r.destination,
			date.Unix()+int64(r.takeoffS), r.takeoffS, r.durationS, recorded, cruise, nullable(map[bool]string{true: "BOMET8"}[r.id == 1]),
			nullable(map[bool]string{true: "BOMET8 TALEB DCT KANIK"}[r.id == 1]))
		require.NoError(t, err)
		if r.points != nil {
			_, err = db.Exec(`INSERT INTO tracks (flight_id, points_zjson) VALUES (?, ?)`, r.id, zjson(t, r.points))
			require.NoError(t, err)
		}
		for _, c := range r.cells {
			_, err = db.Exec(`INSERT INTO flight_cells (cell, flight_id) VALUES (?, ?)`, c, r.id)
			require.NoError(t, err)
		}
	}
	for _, p := range [][]any{{"BCS3", "descent", 4000, 250, -1500, 30}, {"BCS3", "climb", 2000, 210, 2100, 21}, {"BCS3", "climb", 0, 160, 2500, 40}} {
		_, err = db.Exec(`INSERT INTO profiles VALUES (?, ?, ?, ?, ?, ?)`, p...)
		require.NoError(t, err)
	}
	return path
}

var day = []row{
	// CYOW 07:00 to CYYZ, 45 min, through the Ottawa and Toronto cells.
	{id: 1, callsign: "ACA451", operator: "ACA", icao: "BCS3", hex: "c0ffee", origin: "CYOW", destination: "CYYZ",
		takeoffS: 7 * 3600, durationS: 2700, cruise: 23000,
		points: [][]any{{-60, 45.32, -75.66, nil, 12, 70, nil}, {0, 45.33, -75.65, 400, 140, 70, 0, 7000},
			{100, 45.40, -75.50, 4400, 220, 350, 2400, 13000}, {2700, 43.68, -79.62, 600, 130, 240, -700, 3000}},
		cells: []string{"21:-40", "22:-38"}},
	// KATL 23:30 to KJFK, two hours: airborne across midnight.
	{id: 2, callsign: "DAL141", operator: "DAL", icao: "", hex: "a1b2c3", origin: "KATL", destination: "KJFK",
		takeoffS: 23*3600 + 1800, durationS: 7200,
		points: [][]any{{0, 33.6, -84.4, 1000, 160, 60, 2000}, {7200, 40.6, -73.8, 200, 130, 40, -600}},
		cells:  []string{"16:-43", "20:-37"}},
	// CYOW 07:30 departure, no track.
	{id: 3, callsign: "POE150", operator: "POE", icao: "DH8D", hex: "c0f00d", origin: "CYOW", destination: "CYTZ",
		takeoffS: 7*3600 + 1800, durationS: 3000, cells: []string{"22:-38"}},
	// CYYZ 06:50 to CYOW, arriving 07:40.
	{id: 4, callsign: "JZA450", operator: "JZA", icao: "CRJ9", hex: "c0abcd", origin: "CYYZ", destination: "CYOW",
		takeoffS: 6*3600 + 3000, durationS: 3000, cells: []string{"21:-40", "22:-38"}},
}

func ids(flights []timetable.Flight) []int64 {
	var out []int64
	for _, f := range flights {
		out = append(out, f.ID)
	}
	return out
}

func TestOpenChecksTheSchemaAndReadsMeta(t *testing.T) {
	_, err := timetable.Open(build(t, "1", day))
	require.Error(t, err)
	_, err = timetable.Open(filepath.Join(t.TempDir(), "missing.sqlite"))
	require.Error(t, err)

	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	assert.Equal(t, timetable.Meta{Schema: 2, SourceDays: []string{"2026-11-25", "2026-11-26"},
		BuiltAt: "2026-11-26T12:00:00Z", SourceDB: "flights.sqlite", Flights: 4, Routed: 1, ContentSHA256: "abc123"}, tt.Meta())
}

func TestFlightFields(t *testing.T) {
	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()
	got, err := tt.Departing(ctx, "CYOW", wednesday.Add(7*time.Hour), wednesday.Add(7*time.Hour+time.Minute))
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, timetable.Flight{ID: 1, Callsign: "ACA451", Operator: "ACA", ICAOType: "BCS3", ModeS: 0xc0ffee,
		Origin: "CYOW", Destination: "CYYZ", TakeoffAt: wednesday.Add(7 * time.Hour), Takeoff: 7 * time.Hour, Duration: 45 * time.Minute,
		SourceDay: "2026-11-25", CruiseFt: 23000, SID: "BOMET8", Route: "BOMET8 TALEB DCT KANIK"}, got[0])
}

func TestAirborneByTimeAndCell(t *testing.T) {
	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()
	ottawa := []timetable.Cell{{Lat: 22, Lon: -38}}

	got, err := tt.Airborne(ctx, wednesday.Add(7*time.Hour+10*time.Minute), ottawa)
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 4}, ids(got))

	got, err = tt.Airborne(ctx, wednesday.Add(7*time.Hour+35*time.Minute), ottawa)
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 3, 4}, ids(got), "ACA451 lands at 07:45")

	got, err = tt.Airborne(ctx, wednesday.Add(24*time.Hour+30*time.Minute), []timetable.Cell{{Lat: 20, Lon: -37}})
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, ids(got), "airborne across midnight")

	got, err = tt.Airborne(ctx, wednesday.Add(26*time.Hour), []timetable.Cell{{Lat: 20, Lon: -37}})
	require.NoError(t, err)
	assert.Empty(t, got, "landed at 01:30")

	got, err = tt.Airborne(ctx, wednesday.Add(7*time.Hour+10*time.Minute), nil)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestDepartingWraps(t *testing.T) {
	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()

	at := func(d time.Duration) time.Time { return wednesday.Add(d) }
	got, err := tt.Departing(ctx, "CYOW", at(6*time.Hour), at(8*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 3}, ids(got))

	got, err = tt.Departing(ctx, "KATL", at(23*time.Hour), at(25*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, ids(got), "a window across midnight")

	got, err = tt.Departing(ctx, "KATL", at(time.Hour), at(23*time.Hour))
	require.NoError(t, err)
	assert.Empty(t, got)

}

// Every recorded day counts, whatever the date is.
func TestDepartureCounts(t *testing.T) {
	again := day[2]
	again.id, again.recorded = 5, "2026-11-26"
	tt, err := timetable.Open(build(t, "2", append(slices.Clone(day), again)))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()

	got, err := tt.DepartureCounts(t.Context(), "CYOW")
	require.NoError(t, err)
	assert.Equal(t, []timetable.DepartureCount{{AircraftType: "DH8D", Flights: 2},
		{SID: "BOMET8", AircraftType: "BCS3", Flights: 1}}, got)
}

func TestTrackAndInterpolation(t *testing.T) {
	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()

	_, err = tt.Track(ctx, 3)
	require.Error(t, err, "no track recorded")

	track, err := tt.Track(ctx, 1)
	require.NoError(t, err)
	require.Len(t, track, 4)
	assert.Equal(t, timetable.Point{After: -time.Minute, LatDeg: 45.32, LonDeg: -75.66, GroundspeedKts: new(12), TrackDeg: new(70)}, track[0])

	_, ok := track.At(-2 * time.Minute)
	assert.False(t, ok)
	_, ok = track.At(46 * time.Minute)
	assert.False(t, ok)

	p, ok := track.At(0)
	require.True(t, ok)
	assert.Equal(t, track[1], p)

	p, ok = track.At(50 * time.Second)
	require.True(t, ok)
	assert.InDelta(t, 45.365, p.LatDeg, 1e-9)
	assert.InDelta(t, -75.575, p.LonDeg, 1e-9)
	assert.Equal(t, 2400, *p.AltFt)
	assert.Equal(t, 180, *p.GroundspeedKts)
	assert.Equal(t, 30, *p.TrackDeg, "70 to 350 is 80 degrees left, not 280 right")
	assert.Equal(t, 1200, *p.VerticalSpeedFPM)
	require.NotNil(t, p.SelectedAltFt)
	assert.Equal(t, 7000, *p.SelectedAltFt, "a setting is the earlier sample's, never a blend of two")
	assert.Nil(t, track[0].SelectedAltFt, "a point from before the field existed has none")
	assert.Equal(t, 13000, *track[2].SelectedAltFt)

	p, ok = track.At(-30 * time.Second)
	require.True(t, ok)
	assert.Nil(t, p.AltFt, "unknown in one sample is unknown")
	assert.Equal(t, 76, *p.GroundspeedKts)
}

func TestCells(t *testing.T) {
	assert.Equal(t, timetable.Cell{Lat: 22, Lon: -38}, timetable.CellOf(45.32, -75.66))
	cell := timetable.CellOf(45.32, -75.66)
	assert.Equal(t, "22:-38", cell.String())
	assert.Equal(t, timetable.Cell{Lat: -17, Lon: 75}, timetable.CellOf(-33.95, 151.18))
	assert.Equal(t, timetable.Cell{Lat: 0, Lon: 0}, timetable.CellOf(0, 0))

	// Ottawa is 14 NM from its cell's western edge (76 W) and 41 NM from its northern (46 N).
	assert.Equal(t, []timetable.Cell{{Lat: 22, Lon: -38}}, timetable.CellsWithin(45.32, -75.66, 10))
	near := timetable.CellsWithin(45.32, -75.66, 30)
	assert.Equal(t, []timetable.Cell{{Lat: 22, Lon: -39}, {Lat: 22, Lon: -38}}, near)
	assert.Equal(t, []timetable.Cell{{Lat: 21, Lon: -39}, {Lat: 21, Lon: -38}, {Lat: 22, Lon: -39}, {Lat: 22, Lon: -38}},
		timetable.CellsWithin(44.0, -76.0, 30), "a corner touches four")
	assert.Equal(t, []timetable.Cell{{Lat: 25, Lon: -90}, {Lat: 25, Lon: 89}}, timetable.CellsWithin(51.0, 179.9, 10),
		"the antimeridian wraps")
}

func TestTimeOfDay(t *testing.T) {
	assert.Equal(t, 7*time.Hour+5*time.Second,
		timetable.TimeOfDay(time.Date(2026, 11, 26, 7, 0, 5, 0, time.UTC)))
	assert.Equal(t, 12*time.Hour, timetable.TimeOfDay(time.Date(2026, 11, 26, 7, 0, 0, 0, time.FixedZone("EST", -5*3600))))
}

// A week of recorded days flies each day's traffic on its own weekday. The
// latest recording of a weekday is the one flown, and a flight from the day
// before still in the air past midnight is read from that day.
func TestEachDateIsFlownFromItsWeekday(t *testing.T) {
	ottawa := []timetable.Cell{{Lat: 22, Lon: -38}}
	at7 := 7*3600 + 600
	week := []row{
		{id: 10, callsign: "TUE1", hex: "a00001", origin: "CYOW", destination: "CYYZ", takeoffS: 7 * 3600,
			durationS: 2700, cells: []string{"22:-38"}, recorded: "2026-11-17"},
		{id: 11, callsign: "TUE2", hex: "a00002", origin: "CYOW", destination: "CYYZ", takeoffS: 7 * 3600,
			durationS: 2700, cells: []string{"22:-38"}, recorded: "2026-11-24"},
		{id: 12, callsign: "WED1", hex: "a00003", origin: "CYOW", destination: "CYYZ", takeoffS: 7 * 3600,
			durationS: 2700, cells: []string{"22:-38"}, recorded: "2026-11-25"},
		// Tuesday 23:30 to Wednesday 01:30.
		{id: 13, callsign: "TUE3", hex: "a00004", origin: "CYOW", destination: "KJFK", takeoffS: 23*3600 + 1800,
			durationS: 7200, cells: []string{"22:-38"}, recorded: "2026-11-24"},
	}
	tt, err := timetable.Open(build(t, "2", week))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()

	assert.Equal(t, [7]string{"2026-11-25", "2026-11-25", "2026-11-24", "2026-11-25", "2026-11-25", "2026-11-25",
		"2026-11-25"}, tt.Week(), "a weekday with no recording flies the nearest recorded before it")

	nextTuesday := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := tt.Airborne(ctx, nextTuesday.Add(time.Duration(at7)*time.Second), ottawa)
	require.NoError(t, err)
	assert.Equal(t, []int64{11}, ids(got), "Tuesday flies the latest Tuesday, alone")
	assert.Equal(t, time.Date(2026, 11, 24, 7, 0, 0, 0, time.UTC), got[0].TakeoffAt, "the departure as it was recorded")

	nextWednesday := nextTuesday.AddDate(0, 0, 1)
	got, err = tt.Airborne(ctx, nextWednesday.Add(time.Duration(at7)*time.Second), ottawa)
	require.NoError(t, err)
	assert.Equal(t, []int64{12}, ids(got), "Wednesday flies Wednesday")

	got, err = tt.Airborne(ctx, nextWednesday.Add(30*time.Minute), ottawa)
	require.NoError(t, err)
	assert.Equal(t, []int64{13}, ids(got), "Tuesday's late departure is still airborne after midnight")

	got, err = tt.Departing(ctx, "CYOW", nextTuesday.Add(6*time.Hour), nextTuesday.Add(8*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{11}, ids(got))
	got, err = tt.Departing(ctx, "CYOW", nextTuesday.Add(23*time.Hour), nextTuesday.Add(32*time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{13, 12}, ids(got), "a window across midnight reads both days, in order")
}

// A file of one recorded day flies it every day.
func TestOneRecordedDayIsFlownEveryDay(t *testing.T) {
	tt, err := timetable.Open(build(t, "2", day))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	for _, d := range tt.Week() {
		assert.Equal(t, "2026-11-25", d)
	}
	sunday := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	got, err := tt.Airborne(context.Background(), sunday.Add(30*time.Minute), []timetable.Cell{{Lat: 20, Lon: -37}})
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, ids(got), "still airborne past midnight from the day before, flown from the same day")
}

// The default is the timetable beside the executable, wherever it was built
// or unzipped to: a console assumes nothing of the machine it runs on.
func TestDefaultPathIsBesideTheExecutable(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(filepath.Dir(exe), "timetable.sqlite"), timetable.DefaultPath())
}
