// Package timetable is the real day's airline traffic as facts: which flights
// exist, when they fly, what they are, and where they went.
//
// It reads an exported timetable built from days of recorded ADS-B (adsb.lol,
// ODbL 1.0), and nothing else. A flight exists on a date when it was recorded
// on the same weekday, at the same UTC time of day
// (docs/architecture/traffic.md): a pilot flying on a Tuesday meets Tuesday's
// traffic, not several days stacked on one clock.
//
// Who flies, what type, from where, and the runway ends, procedures and route
// the recorded flight used come from here. They are what the flight files; the
// runway and procedure it is given, and every vector, come from the
// controllers.
//
// The package decides nothing and holds no state beyond the open file.
package timetable

import (
	"bytes"
	"compress/zlib"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver; pure Go, no C toolchain
)

// Day is the length of the clock a flight's time of day is on.
const Day = 24 * time.Hour

// Flight is one row of the timetable.
type Flight struct {
	ID           int64
	Callsign     string
	Operator     string // ICAO operator designator, "" when unknown
	ICAOType     string // "" when unknown
	Registration string
	// ModeS is the 24-bit address the aircraft broadcast, parsed from hex.
	ModeS       uint32
	Origin      string
	Destination string
	// TakeoffAt is the moment the flight actually took off, as recorded.
	TakeoffAt time.Time
	// Takeoff is the time of day, UTC, the flight took off: 0 <= Takeoff < Day.
	Takeoff time.Duration
	// Duration is take-off to landing. Takeoff+Duration may pass midnight.
	Duration  time.Duration
	SourceDay string // the take-off date it was recorded on, YYYY-MM-DD
	CruiseFt  int    // 0 when unknown
	// Derived by the exporter from where the track went against the
	// simulator's navdata: the runway ends it used, the SID and STAR whose
	// fixes it followed, and the route as a planner files it, airway points
	// joined by DCT. "" where nothing could be derived, and in a timetable
	// exported without navdata.
	DepartureRunway, ArrivalRunway, SID, STAR, Route string
}

// Point is one sample of a recorded track. After is the time since take-off
// (negative before it). A nil value is one the aircraft did not report.
type Point struct {
	After            time.Duration
	LatDeg, LonDeg   float64
	AltFt            *int
	GroundspeedKts   *int
	TrackDeg         *int
	VerticalSpeedFPM *int
	// SelectedAltFt is the altitude the crew had set on the autopilot, as
	// ADS-B downlinked it (readsb's nav_altitude_mcp): the nearest thing on
	// record to the altitude the aircraft was cleared to then. The exporter
	// carries a setting forward until the crew changes it. Nil where none was
	// heard, and in a timetable exported before it was extracted.
	SelectedAltFt *int
}

// Track is a flight's recorded path, ordered by After.
type Track []Point

// Cell is one CellDeg-square area cell, named by floor(coordinate/CellDeg).
type Cell struct{ Lat, Lon int }

// Meta is what the file says about itself.
type Meta struct {
	Schema     int
	SourceDays []string
	BuiltAt    string
	SourceDB   string
	Flights    int
	// Routed is how many flights carry a filed route, counted when the file is
	// opened. The exporter derives routes only when it is given the
	// simulator's navdata (--xplane); without it every flight files a
	// destination alone and no AI aircraft flies a route.
	Routed        int
	ContentSHA256 string
}

// Timetable is an open, read-only timetable file. Safe for concurrent use.
type Timetable struct {
	db   *sql.DB
	meta Meta
	// week is the source day each weekday is flown from: the latest one
	// recorded on that weekday, or "" where none was.
	week [7]string
}

// CellOf is the cell a position lies in.
func CellOf(latDeg, lonDeg float64) Cell {
	return Cell{Lat: int(math.Floor(latDeg / CellDeg)), Lon: int(math.Floor(lonDeg / CellDeg))}
}

// String is the cell as the file stores it: "<lat>:<lon>", e.g. "22:-38".
func (c *Cell) String() string {
	return fmt.Sprintf("%d:%d", c.Lat, c.Lon)
}

// CellsWithin is every cell that holds any point within radiusNM of the
// position: the cell of the position and each neighbour whose nearest edge is
// within reach. Sorted by Lat, then Lon. Used to ask for the flights near a
// pilot without reading the whole day.
func CellsWithin(latDeg, lonDeg, radiusNM float64) []Cell {
	c := CellOf(latDeg, lonDeg)
	var cells []Cell
	seen := make(map[Cell]bool)

	for dLat := -1; dLat <= 1; dLat++ {
		for dLon := -1; dLon <= 1; dLon++ {
			la := c.Lat + dLat
			lo := c.Lon + dLon

			latRange := []float64{float64(la * 2), float64(la*2 + 2)}
			lonRange := []float64{float64(lo * 2), float64(lo*2 + 2)}

			clampedLat := math.Max(latRange[0], math.Min(latRange[1], latDeg))
			clampedLon := math.Max(lonRange[0], math.Min(lonRange[1], lonDeg))

			dLatRad := (clampedLat - latDeg) * math.Pi / 180
			dLonRad := (clampedLon - lonDeg) * math.Pi / 180
			lat1Rad := latDeg * math.Pi / 180
			lat2Rad := clampedLat * math.Pi / 180

			a := math.Sin(dLatRad/2)*math.Sin(dLatRad/2) +
				math.Cos(lat1Rad)*math.Cos(lat2Rad)*math.Sin(dLonRad/2)*math.Sin(dLonRad/2)
			c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
			distanceNM := 3440.065 * c

			if distanceNM <= radiusNM {
				loNorm := ((lo+90)%180+180)%180 - 90

				// Skip cells that are outside valid latitude range
				if la*2 < -90 || la*2 >= 90 {
					continue
				}

				cell := Cell{Lat: la, Lon: loNorm}
				if !seen[cell] {
					seen[cell] = true
					cells = append(cells, cell)
				}
			}
		}
	}

	sort.Slice(cells, func(i, j int) bool {
		if cells[i].Lat != cells[j].Lat {
			return cells[i].Lat < cells[j].Lat
		}
		return cells[i].Lon < cells[j].Lon
	})

	return cells
}

// TimeOfDay is t's time of day in UTC, in [0, Day).
func TimeOfDay(t time.Time) time.Duration {
	u := t.UTC()
	return time.Duration(u.Hour())*time.Hour + time.Duration(u.Minute())*time.Minute +
		time.Duration(u.Second())*time.Second + time.Duration(u.Nanosecond())
}

// Open opens a timetable read-only and checks its schema version.
func Open(path string) (*Timetable, error) {
	_, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("timetable: file %q does not exist", path)
	}

	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, err
	}

	meta, week, err := read(db, path)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Timetable{db: db, meta: meta, week: week}, nil
}

// read is what an open file says about itself and the source day of each
// weekday. The caller closes the file.
func read(db *sql.DB, path string) (Meta, [7]string, error) {
	if err := db.Ping(); err != nil {
		return Meta{}, [7]string{}, err
	}
	meta, err := readMeta(db, path)
	if err != nil {
		return Meta{}, [7]string{}, err
	}
	if err = db.QueryRow(`SELECT COUNT(*) FROM flights WHERE TRIM(COALESCE(route, '')) <> ''`).Scan(&meta.Routed); err != nil {
		return Meta{}, [7]string{}, err
	}
	week, err := readWeek(db)
	return meta, week, err
}

// readMeta is what the file says about itself, refused where its schema is not
// the one this console reads.
func readMeta(db *sql.DB, path string) (Meta, error) {
	rows, err := db.Query("SELECT key, value FROM meta")
	if err != nil {
		return Meta{}, err
	}
	defer func() { _ = rows.Close() }()

	meta := Meta{}
	for rows.Next() {
		var key, value string
		if err = rows.Scan(&key, &value); err != nil {
			return Meta{}, err
		}

		switch key {
		case "schema":
			meta.Schema, err = strconv.Atoi(value)
			if err != nil {
				return Meta{}, fmt.Errorf("timetable: %s has schema %q, this console reads %d", path, value, SchemaVersion)
			}
			if meta.Schema != SchemaVersion {
				return Meta{}, fmt.Errorf("timetable: %s has schema %q, this console reads %d", path, value, SchemaVersion)
			}
		case "source_days":
			parts := strings.Split(value, ",")
			for _, part := range parts {
				if s := strings.TrimSpace(part); s != "" {
					meta.SourceDays = append(meta.SourceDays, s)
				}
			}
		case "built_at":
			meta.BuiltAt = value
		case "source_db":
			meta.SourceDB = value
		case "flights":
			meta.Flights, _ = strconv.Atoi(value)
		case "content_sha256":
			meta.ContentSHA256 = value
		}
	}

	if err = rows.Err(); err != nil {
		return Meta{}, err
	}

	if meta.Schema != SchemaVersion {
		return Meta{}, fmt.Errorf("timetable: %s has schema %d, this console reads %d", path, meta.Schema, SchemaVersion)
	}
	return meta, nil
}

// readWeek is the latest source day recorded on each weekday.
func readWeek(db *sql.DB) ([7]string, error) {
	var week [7]string
	rows, err := db.Query(`SELECT DISTINCT source_day FROM flights ORDER BY source_day`)
	if err != nil {
		return week, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var day string
		if err := rows.Scan(&day); err != nil {
			return week, err
		}
		date, err := time.Parse(dateLayout, day)
		if err != nil {
			return week, fmt.Errorf("timetable: source day %q: %w", day, err)
		}
		week[date.Weekday()] = day
	}
	return week, rows.Err()
}

const dateLayout = "2006-01-02"

// DayFor is the source day a date is flown from: the one recorded on its
// weekday (UTC). A weekday nothing was recorded on is flown from the nearest
// recorded weekday before it, so a file of one day flies that day every day.
// "" only for an empty timetable.
func (t *Timetable) DayFor(date time.Time) string {
	w := int(date.UTC().Weekday())
	for back := range 7 {
		if day := t.week[(w-back+7)%7]; day != "" {
			return day
		}
	}
	return ""
}

// Week is the source day each weekday is flown from, Sunday first, as
// DayFor answers it.
func (t *Timetable) Week() [7]string {
	var week [7]string
	sunday := time.Date(2006, 1, 1, 0, 0, 0, 0, time.UTC)
	for w := range week {
		week[w] = t.DayFor(sunday.AddDate(0, 0, w))
	}
	return week
}

// midnight is the start of t's UTC date.
func midnight(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// seconds is whole seconds from date to t, as the file counts them.
func seconds(t, date time.Time) int64 { return int64(t.Sub(date) / time.Second) }

// Meta is what the file says about itself.
func (t *Timetable) Meta() Meta { return t.meta }

// Close closes the file.
func (t *Timetable) Close() error { return t.db.Close() }

// scanFlights scans rows into a slice of Flight structs.
func scanFlights(rows *sql.Rows) ([]Flight, error) {
	flights := make([]Flight, 0)
	for rows.Next() {
		var f Flight
		var operator, icaoType, registration, departureRunway, arrivalRunway, sid, star, route sql.NullString
		var cruiseFt sql.NullInt64
		var takeoffAt, takeoffS, durationS int64
		var hex string
		if err := rows.Scan(&f.ID, &f.Callsign, &operator, &icaoType, &registration,
			&hex, &f.Origin, &f.Destination, &takeoffAt, &takeoffS, &durationS, &f.SourceDay,
			&cruiseFt, &departureRunway, &arrivalRunway, &sid, &star, &route); err != nil {
			return nil, err
		}
		f.Operator, f.ICAOType, f.Registration = operator.String, icaoType.String, registration.String
		f.DepartureRunway, f.ArrivalRunway = departureRunway.String, arrivalRunway.String
		f.SID, f.STAR, f.Route = sid.String, star.String, route.String
		f.CruiseFt = int(cruiseFt.Int64)
		f.TakeoffAt = time.Unix(takeoffAt, 0).UTC()
		f.Takeoff = time.Duration(takeoffS) * time.Second
		f.Duration = time.Duration(durationS) * time.Second
		if address, err := strconv.ParseUint(hex, 16, 32); err == nil {
			f.ModeS = uint32(address)
		}
		flights = append(flights, f)
	}
	return flights, rows.Err()
}

// columns is what scanFlights reads, in its order, of the flights table f.
const columns = `f.id, f.callsign, f.operator, f.icao_type, f.registration, f.hex, f.origin, f.destination,
	f.takeoff_at, f.takeoff_s, f.duration_s, f.source_day, f.cruise_ft, f.departure_runway, f.arrival_runway,
	f.sid, f.star, f.route`

// Airborne is every flight in the air at the moment at whose track passes
// through any of cells: it took off no later than at and has not landed. Which
// flights a date has comes from the day it is flown from (DayFor), so at reads
// the flights of its own date's weekday and those of the day before still
// airborne past midnight. Ordered by ID. No cells means none.
func (t *Timetable) Airborne(ctx context.Context, at time.Time, cells []Cell) ([]Flight, error) {
	if len(cells) == 0 {
		return []Flight{}, nil
	}
	args := make([]any, 0, len(cells)+6)
	for _, c := range cells {
		args = append(args, c.String())
	}
	today := midnight(at)
	var when []string
	for _, date := range []time.Time{today, today.AddDate(0, 0, -1)} {
		day := t.DayFor(date)
		if day == "" {
			continue
		}
		since := seconds(at, date)
		when = append(when, `(f.source_day = ? AND f.takeoff_s <= ? AND ? - f.takeoff_s < f.duration_s)`)
		args = append(args, day, since, since)
	}
	if len(when) == 0 {
		return []Flight{}, nil
	}
	query := `SELECT DISTINCT ` + columns + `
		FROM flights f JOIN flight_cells c ON c.flight_id = f.id
		WHERE c.cell IN (` + strings.Repeat("?,", len(cells)-1) + `?)
		AND (` + strings.Join(when, " OR ") + `) ORDER BY f.id`
	rows, err := t.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return scanFlights(rows)
}

// Departing is every flight taking off from airport in [from, to), each date
// in the window read from the day it is flown from. Ordered by when it takes
// off, then ID. A window of more than a day is cut to one.
func (t *Timetable) Departing(ctx context.Context, airport string, from, to time.Time) ([]Flight, error) {
	return t.window(ctx, "f.origin", "f.takeoff_s", airport, from, to, 0)
}

// DepartureCount is how many recorded flights left an airport the same way.
type DepartureCount struct {
	// SID, Runway and AircraftType are empty where the recording does not say.
	SID, Runway, AircraftType string
	Flights                   int
}

// DepartureCounts is an airport's departures over every day recorded, so the answer
// does not change with the date.
func (t *Timetable) DepartureCounts(ctx context.Context, airport string) ([]DepartureCount, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT ifnull(sid, ''), ifnull(departure_runway, ''), ifnull(icao_type, ''), count(*)
		FROM flights WHERE origin = ? GROUP BY 1, 2, 3 ORDER BY 1, 2, 3`, airport)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var counts []DepartureCount
	for rows.Next() {
		var c DepartureCount
		if err := rows.Scan(&c.SID, &c.Runway, &c.AircraftType, &c.Flights); err != nil {
			return nil, err
		}
		counts = append(counts, c)
	}
	return counts, rows.Err()
}

// window is the flights whose airport column is airport and whose moment is in
// [from, to). The moment is the date they are flown on plus the seconds that
// column counts from it. daysBefore is how many dates before from's can reach
// it.
func (t *Timetable) window(ctx context.Context, column, moment, airport string, from, to time.Time, daysBefore int) ([]Flight, error) {
	if to.Sub(from) > Day {
		to = from.Add(Day)
	}
	type found struct {
		at time.Time
		f  Flight
	}
	var all []found
	if !to.After(from) {
		return []Flight{}, nil
	}
	last := midnight(to.Add(-time.Nanosecond))
	for date := midnight(from).AddDate(0, 0, -daysBefore); !date.After(last); date = date.AddDate(0, 0, 1) {
		day := t.DayFor(date)
		if day == "" {
			continue
		}
		rows, err := t.db.QueryContext(ctx, `SELECT `+columns+` FROM flights f
			WHERE `+column+` = ? AND f.source_day = ? AND `+moment+` >= ? AND `+moment+` < ?
			ORDER BY `+moment+`, f.id`, airport, day, seconds(from, date), seconds(to, date))
		if err != nil {
			return nil, err
		}
		flights, err := scanFlights(rows)
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		for _, f := range flights {
			at := date.Add(f.Takeoff)
			if column == "f.destination" {
				at = at.Add(f.Duration)
			}
			all = append(all, found{at, f})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].at.Equal(all[j].at) {
			return all[i].at.Before(all[j].at)
		}
		return all[i].f.ID < all[j].f.ID
	})
	out := make([]Flight, len(all))
	for i, x := range all {
		out[i] = x.f
	}
	return out, nil
}

// Track is a flight's recorded track. A flight with no track is an error.
func (t *Timetable) Track(ctx context.Context, id int64) (Track, error) {
	row := t.db.QueryRowContext(ctx, "SELECT points_zjson FROM tracks WHERE flight_id = ?", id)
	var zjson []byte
	if err := row.Scan(&zjson); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("timetable: flight %d has no track", id)
		}
		return nil, err
	}

	reader, err := zlib.NewReader(bytes.NewReader(zjson))
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}

	var rawPoints [][]*float64
	if err = json.Unmarshal(data, &rawPoints); err != nil {
		return nil, err
	}

	track := make(Track, len(rawPoints))
	for i, p := range rawPoints {
		if len(p) < 7 || p[0] == nil || p[1] == nil || p[2] == nil {
			return nil, fmt.Errorf("timetable: flight %d track point %d has invalid data", id, i)
		}

		track[i].After = time.Duration(*p[0] * float64(time.Second))
		track[i].LatDeg = *p[1]
		track[i].LonDeg = *p[2]

		if p[3] != nil {
			v := int(math.Round(*p[3]))
			track[i].AltFt = &v
		}
		if p[4] != nil {
			v := int(math.Round(*p[4]))
			track[i].GroundspeedKts = &v
		}
		if p[5] != nil {
			v := int(math.Round(*p[5]))
			track[i].TrackDeg = &v
		}
		if p[6] != nil {
			v := int(math.Round(*p[6]))
			track[i].VerticalSpeedFPM = &v
		}
		if len(p) > 7 && p[7] != nil {
			v := int(math.Round(*p[7]))
			track[i].SelectedAltFt = &v
		}
	}

	return track, nil
}

// At is the track's state after the given time since take-off, interpolated
// linearly between the two samples around it (headings the short way round,
// a value nil in either sample nil). False before the first sample or after
// the last.
func (tr Track) At(after time.Duration) (Point, bool) {
	if len(tr) == 0 {
		return Point{}, false
	}

	if after < tr[0].After || after > tr[len(tr)-1].After {
		return Point{}, false
	}

	for i, p := range tr {
		if p.After == after {
			return p, true
		}
		if i+1 < len(tr) && tr[i].After < after && after < tr[i+1].After {
			a := tr[i]
			b := tr[i+1]

			f := float64(after-a.After) / float64(b.After-a.After)

			p := Point{
				After:  after,
				LatDeg: a.LatDeg + (b.LatDeg-a.LatDeg)*f,
				LonDeg: a.LonDeg + (b.LonDeg-a.LonDeg)*f,
			}

			if a.AltFt != nil && b.AltFt != nil {
				v := int(math.Round(float64(*a.AltFt) + (float64(*b.AltFt)-float64(*a.AltFt))*f))
				p.AltFt = &v
			}
			if a.GroundspeedKts != nil && b.GroundspeedKts != nil {
				v := int(math.Round(float64(*a.GroundspeedKts) + (float64(*b.GroundspeedKts)-float64(*a.GroundspeedKts))*f))
				p.GroundspeedKts = &v
			}
			if a.VerticalSpeedFPM != nil && b.VerticalSpeedFPM != nil {
				v := int(math.Round(float64(*a.VerticalSpeedFPM) + (float64(*b.VerticalSpeedFPM)-float64(*a.VerticalSpeedFPM))*f))
				p.VerticalSpeedFPM = &v
			}

			// A setting is not interpolated: it is the earlier sample's until
			// the crew changes it, which the later sample records.
			p.SelectedAltFt = a.SelectedAltFt

			// The short way round, so 350 to 010 passes through north.
			if a.TrackDeg != nil && b.TrackDeg != nil {
				d := math.Mod(float64(*b.TrackDeg)-float64(*a.TrackDeg)+540, 360) - 180
				v := float64(*a.TrackDeg) + d*f
				v = math.Mod(v+360, 360)
				if v == 360 {
					v = 0
				}
				trackDeg := int(math.Round(v))
				p.TrackDeg = &trackDeg
			}

			return p, true
		}
	}

	return Point{}, false
}

// DefaultPath is where the console looks for the timetable when nothing names
// it: timetable.sqlite beside the executable. An empty string means the
// executable's own directory cannot be found, and the console flies no
// traffic.
func DefaultPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "timetable.sqlite")
}
