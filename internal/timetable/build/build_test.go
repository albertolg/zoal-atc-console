package build_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/timetable/build"
)

// noon is on Saturday 12 December 2026.
var noon = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

// installation is an X-Plane with two fields 240 NM apart on the 45th
// parallel, a SID off one, a STAR onto the other and an airway between.
func installation(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "Resources", "default data")
	require.NoError(t, os.MkdirAll(filepath.Join(data, "CIFP"), 0o755))
	write := func(name, text string) {
		require.NoError(t, os.WriteFile(filepath.Join(data, name), []byte(text), 0o600))
	}
	fixes := "I\n1200 Version\n\n"
	for _, fix := range []struct {
		ident string
		lon   float64
	}{{"SIDAA", -79.8}, {"SIDBB", -79.5}, {"MIDDL", -77.2}, {"STARA", -74.9}, {"STARB", -74.6}} {
		fixes += fmt.Sprintf("45.0 %f %s ENRT CY 1\n", fix.lon, fix.ident)
	}
	write("earth_fix.dat", fixes+"99\n")
	write("earth_nav.dat", "I\n1200 Version\n\n99\n")
	write("earth_awy.dat", "I\n1100 Version\n\nSIDBB CY 11 MIDDL CY 11 N 1 180 450 J1\nMIDDL CY 11 STARA CY 11 N 1 180 450 J1\n99\n")
	leg := func(kind, name, runway, fix string) string {
		return fmt.Sprintf("%s:010,5,%s,%s,%s,CY,E,A,    , ,   ,TF, , , , , ,      ,    ,    ,    ,    , ,     ,     ,     , ,   ,    ,   , , , , , , , , ;\n",
			kind, name, runway, fix)
	}
	end := func(ident, lon string) string {
		return fmt.Sprintf("RWY:RW%s ,     ,      ,00300, ,    , ,   ;N45000000,W%s,0000;\n", ident, lon)
	}
	write("CIFP/CAAA.dat", end("09", "080020000")+end("27", "079580000")+
		leg("SID", "LEAVE1", "RW09", "SIDAA")+leg("SID", "LEAVE1", "RW09", "SIDBB"))
	write("CIFP/CBBB.dat", end("09", "074220000")+end("27", "074180000")+
		leg("STAR", "REACH2", "RW09", "STARA")+leg("STAR", "REACH2", "RW09", "STARB"))
	return root
}

// trace is an aircraft's day: from one field to the other, taking off at.
func trace(hex, callsign string, at time.Time) []byte {
	var rows [][]any
	add := func(after, lon float64, alt any, gs, vs float64) {
		rows = append(rows, []any{after, 45.0, lon, alt, gs, 90.0, 0, vs, nil})
	}
	add(0, -80.03, "ground", 5, 0)
	rows[0][8] = map[string]any{"flight": callsign + "  ", "nav_altitude_mcp": 35000}
	const flight = 2400.0 // 40 minutes
	for s := 0.0; s <= flight; s += 10 {
		along := s / flight
		alt := math.Min(35000, math.Min(s, flight-s)*40+300)
		vs := 0.0
		if alt < 35000 {
			vs = math.Copysign(2400, flight/2-s)
		}
		add(60+s, -80+along*5.66, alt, 360, vs)
	}
	add(60+flight+30, -74.32, "ground", 20, 0)
	text, _ := json.Marshal(map[string]any{"icao": hex, "r": "C-FABC", "t": "BCS3",
		"timestamp": float64(at.Unix() - 60), "trace": rows})
	return text
}

// archive is a day of traces packed as adsb.lol packs one.
func archive(t *testing.T, traces ...[]byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	put := func(name string, body []byte) {
		require.NoError(t, w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}))
		_, err := w.Write(body)
		require.NoError(t, err)
	}
	put("./acas/acas.csv", []byte("not a trace"))
	for i, body := range traces {
		var packed bytes.Buffer
		z := gzip.NewWriter(&packed)
		_, err := z.Write(body)
		require.NoError(t, err)
		require.NoError(t, z.Close())
		put(fmt.Sprintf("./traces/%02d/trace_full_%06d.json", i, i), packed.Bytes())
	}
	require.NoError(t, w.Close())
	return out.Bytes()
}

// days is an archive in memory, by date.
type days map[string][]byte

func (d days) Open(_ context.Context, day time.Time) (build.Recording, error) {
	packed, found := d[day.Format(time.DateOnly)]
	if !found {
		return build.Recording{}, build.ErrNotPublished
	}
	return build.Recording{Tar: io.NopCloser(bytes.NewReader(packed)), Bytes: int64(len(packed))}, nil
}

func builder(t *testing.T, path string, from build.Archive, now time.Time) *build.Builder {
	t.Helper()
	b, err := build.New(installation(t), path, from, build.Config{Workers: 2, Now: func() time.Time { return now }}, nil)
	require.NoError(t, err)
	return b
}

// open is the timetable as a console reads it.
func open(t *testing.T, path string) *timetable.Timetable {
	t.Helper()
	day, err := timetable.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = day.Close() })
	return day
}

// unfinished is what builds have left beside a timetable.
func unfinished(t *testing.T, path string) []string {
	t.Helper()
	left, err := filepath.Glob(path + ".building*")
	require.NoError(t, err)
	return left
}

func TestARecordedDayBecomesATimetable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timetable.sqlite")
	b := builder(t, path, days{"2026-12-12": archive(t,
		trace("c00001", "ACA451", noon), trace("~c00002", "ACA452", noon), []byte("{broken"))}, noon.AddDate(0, 0, 1))
	require.NoError(t, b.Build(t.Context(), build.Request{Days: 1}))

	into := open(t, path)
	flying, err := into.Airborne(t.Context(), noon.Add(20*time.Minute), timetable.CellsWithin(45, -77.2, 30))
	require.NoError(t, err)
	require.Len(t, flying, 1, "a ground station's own number is not an aircraft")
	f := flying[0]
	assert.Equal(t, "ACA451", f.Callsign)
	assert.Equal(t, "ACA", f.Operator)
	assert.Equal(t, "BCS3", f.ICAOType)
	assert.Equal(t, uint32(0xc00001), f.ModeS)
	assert.Equal(t, noon, f.TakeoffAt)
	assert.Equal(t, "2026-12-12", f.SourceDay)
	assert.Equal(t, 35000, f.CruiseFt)
	assert.Equal(t, "CAAA 09 CBBB 09", f.Origin+" "+f.DepartureRunway+" "+f.Destination+" "+f.ArrivalRunway)
	assert.Equal(t, "LEAVE1 SIDBB DCT MIDDL DCT STARA REACH2", f.Route)

	track, err := into.Track(t.Context(), f.ID)
	require.NoError(t, err)
	at, ok := track.At(20 * time.Minute)
	require.True(t, ok)
	assert.Equal(t, 35000, *at.AltFt)
	assert.Equal(t, 35000, *at.SelectedAltFt, "a setting holds until it is changed")
	assert.InDelta(t, -77.17, at.LonDeg, 0.02)

	assert.Equal(t, 1, into.Meta().Routed)
	assert.Empty(t, unfinished(t, path))
}

// A day takes the place of its weekday and leaves the others, and a flight
// keeps its ID through every build.
func TestADayReplacesItsWeekday(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timetable.sqlite")
	recorded := days{}
	for _, back := range []int{0, 1, 7} {
		day := noon.AddDate(0, 0, -back)
		recorded[day.Format(time.DateOnly)] = archive(t, trace("c00001", "ACA451", day))
	}
	b := builder(t, path, recorded, noon.AddDate(0, 0, 1))
	leaving := func(day time.Time) []timetable.Flight {
		flights, err := open(t, path).Departing(t.Context(), "CAAA", day.Add(-time.Hour), day.Add(time.Hour))
		require.NoError(t, err)
		require.Len(t, flights, 1)
		return flights
	}
	require.NoError(t, b.Build(t.Context(), build.Request{Date: "2026-12-05"}))
	require.NoError(t, b.Build(t.Context(), build.Request{Date: "2026-12-11"}))
	friday := leaving(noon.AddDate(0, 0, -1))[0].ID
	assert.Equal(t, "2026-12-05", leaving(noon)[0].SourceDay)

	require.NoError(t, b.Build(t.Context(), build.Request{Days: 2}))
	assert.Equal(t, []string{"2026-12-11", "2026-12-12"}, open(t, path).Meta().SourceDays)
	assert.Equal(t, "2026-12-12", leaving(noon)[0].SourceDay)
	assert.Equal(t, friday, leaving(noon.AddDate(0, 0, -1))[0].ID)
}

func TestABuildThatFailsLeavesTheTimetable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "timetable.sqlite")
	whole := archive(t, trace("c00001", "ACA451", noon))
	recorded := days{"2026-12-12": whole, "2026-12-11": whole[:len(whole)/2], "2026-12-10": archive(t)}
	b := builder(t, path, recorded, noon.AddDate(0, 0, 1))
	require.NoError(t, b.Build(t.Context(), build.Request{Days: 1}))
	for _, date := range []string{"2026-12-11", "2026-12-10", "2026-12-09"} {
		require.Error(t, b.Build(t.Context(), build.Request{Date: date}), date)
		assert.Equal(t, []string{"2026-12-12"}, open(t, path).Meta().SourceDays)
		assert.Empty(t, unfinished(t, path))
	}
	for _, refused := range []build.Request{{}, {Days: 8}, {Date: "yesterday"}, {Days: 1, Date: "2026-12-12"}} {
		assert.ErrorIs(t, b.Build(t.Context(), refused), build.ErrRequest)
	}
}

// A day is split between assets, and a connection that drops goes on from the
// byte it reached.
func TestADownloadGoesOnFromWhereItStopped(t *testing.T) {
	body := strings.Repeat("0123456789", 1000)
	var ranges []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/adsblol/globe_history_2026/releases/tags/v2026.12.12-planes-readsb-prod-0":
			_, _ = fmt.Fprintf(w, `{"assets":[{"name":"d.tar.ab","size":4000,"browser_download_url":"%[1]s/ab"},
				{"name":"d.tar.aa","size":6000,"browser_download_url":"%[1]s/aa"},{"name":"notes.txt","size":3}]}`, server.URL)
		case "/aa", "/ab":
			part := body[:6000]
			if r.URL.Path == "/ab" {
				part = body[6000:]
			}
			asked := r.Header.Get("Range")
			ranges = append(ranges, r.URL.Path+" "+asked)
			if asked == "" && r.URL.Path == "/aa" {
				w.Header().Set("Content-Length", "6000")
				_, _ = io.WriteString(w, part[:2500]) // and the connection drops
				return
			}
			http.ServeContent(w, r, "", time.Time{}, strings.NewReader(part))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	from := &build.AdsbLol{API: server.URL, Wait: time.Millisecond}
	day, err := from.Open(t.Context(), noon)
	require.NoError(t, err)
	assert.Equal(t, int64(10000), day.Bytes)
	got, err := io.ReadAll(day.Tar)
	require.NoError(t, err)
	assert.Equal(t, body, string(got))
	assert.Equal(t, []string{"/aa ", "/aa bytes=2500-", "/ab "}, ranges)
	require.NoError(t, day.Tar.Close())

	_, err = from.Open(t.Context(), noon.AddDate(0, 0, 1))
	assert.ErrorIs(t, err, build.ErrNotPublished)
}

// Routes read from the navdata X-Plane ships can be years out of date, so a
// build says which cycle it reads and warns when it is not an installed one.
func TestABuildSaysWhichCycleItReads(t *testing.T) {
	root := installation(t)
	built := func() string {
		var logged bytes.Buffer
		b, err := build.New(root, filepath.Join(t.TempDir(), "timetable.sqlite"),
			days{"2026-12-12": archive(t, trace("c00001", "ACA451", noon))}, build.Config{Workers: 1},
			slog.New(slog.NewTextHandler(&logged, nil)))
		require.NoError(t, err)
		require.NoError(t, b.Build(t.Context(), build.Request{Date: "2026-12-12"}))
		return logged.String()
	}
	shipped := built()
	assert.Contains(t, shipped, "installed_cycle=unknown airports_from_it=0 airports_from_xplane=2")
	assert.Contains(t, shipped, "level=WARN")

	custom := filepath.Join(root, "Custom Data")
	require.NoError(t, os.CopyFS(custom, os.DirFS(filepath.Join(root, "Resources", "default data"))))
	require.NoError(t, os.WriteFile(filepath.Join(custom, "cycle.json"), []byte(`{"cycle":"2612","revision":"2"}`), 0o600))
	installed := built()
	assert.Contains(t, installed, `installed_cycle="2612 rev 2" airports_from_it=2 airports_from_xplane=0`)
	assert.NotContains(t, installed, "level=WARN")

	require.NoError(t, os.Remove(filepath.Join(custom, "earth_awy.dat")))
	assert.Contains(t, built(), "level=WARN", "one file from X-Plane's own is enough")
}
