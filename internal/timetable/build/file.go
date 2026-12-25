package build

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// file is a timetable being written beside the one it will replace.
type file struct {
	path     string
	db       *sql.DB
	tx       *sql.Tx
	insert   [3]*sql.Stmt // flights, tracks, cells
	profiles profiles
	// flights is how many have been added, and routed how many of them have a
	// route.
	flights, routed int
}

// abandoned is how old a file being written is before the build writing it
// must have died: a day takes minutes on a computer and an hour on a slow line.
const abandoned = 24 * time.Hour

// create starts the timetable that will replace the one at path, in the same
// folder, which the rename that finishes it needs.
func create(ctx context.Context, path string) (*file, error) {
	left, err := filepath.Glob(path + ".building-*")
	if err != nil {
		return nil, err
	}
	for _, old := range left {
		if info, err := os.Stat(old); err == nil && time.Since(info.ModTime()) > abandoned {
			_ = os.Remove(old)
		}
	}
	empty, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".building-*")
	if err != nil {
		return nil, err
	}
	path = empty.Name()
	// Readable by a console run as somebody else.
	if err := errors.Join(empty.Chmod(0o644), empty.Close()); err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return nil, errors.Join(err, os.Remove(path))
	}
	// One connection, so the settings and the attached file are always there.
	db.SetMaxOpenConns(1)
	f := &file{path: path, db: db, profiles: profiles{}}
	// Nothing here outlives a crash: the file is only used once it is whole.
	for _, statement := range []string{"PRAGMA journal_mode=OFF", "PRAGMA synchronous=OFF", timetable.Schema} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return nil, errors.Join(err, f.discard())
		}
	}
	if err := f.begin(ctx); err != nil {
		return nil, errors.Join(err, f.discard())
	}
	return f, nil
}

func (f *file) begin(ctx context.Context) error {
	var err error
	if f.tx, err = f.db.BeginTx(ctx, nil); err != nil {
		return err
	}
	for i, statement := range []string{
		`INSERT OR IGNORE INTO flights (id, callsign, operator, icao_type, registration, hex, origin, destination,
			takeoff_at, takeoff_s, duration_s, source_day, cruise_ft, departure_runway, arrival_runway, sid, star, route)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		`INSERT INTO tracks (flight_id, points_zjson) VALUES (?, ?)`,
		`INSERT INTO flight_cells (cell, flight_id) VALUES (?, ?)`,
	} {
		if f.insert[i], err = f.tx.PrepareContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

// add writes one flight, once.
func (f *file) add(ctx context.Context, r *row) error {
	var cruise any
	if r.cruiseFt >= 0 {
		cruise = r.cruiseFt
	}
	added, err := f.insert[0].ExecContext(ctx, r.id, r.callsign, known(r.operator), known(r.icaoType),
		known(r.registration), r.hex, r.origin, r.destination, r.takeoff.Unix(),
		int64(timetable.TimeOfDay(r.takeoff)/time.Second), int64(r.duration/time.Second), r.takeoff.Format(time.DateOnly),
		cruise, known(r.filed.departureRunway), known(r.filed.arrivalRunway), known(r.filed.sid), known(r.filed.star),
		known(r.filed.route))
	if err != nil {
		return err
	}
	if n, err := added.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err := f.insert[1].ExecContext(ctx, r.id, r.track); err != nil {
		return err
	}
	for _, cell := range r.cells {
		if _, err := f.insert[2].ExecContext(ctx, cell.String(), r.id); err != nil {
			return err
		}
	}
	f.profiles.add(r.climbs)
	f.flights++
	if r.filed.route != "" {
		f.routed++
	}
	return nil
}

// known is a column's value, NULL where it is not known.
func known(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// keep copies the flights of days out of the timetable at path, with the
// profiles of the types this one has none for.
func (f *file) keep(ctx context.Context, path string, days []string) error {
	if err := f.writeProfiles(ctx); err != nil {
		return err
	}
	if err := f.tx.Commit(); err != nil { // a file is not attached inside a transaction
		return err
	}
	f.tx = nil
	if len(days) == 0 {
		return nil
	}
	if _, err := f.db.ExecContext(ctx, `ATTACH DATABASE ? AS old`, path); err != nil {
		return err
	}
	args := make([]any, len(days))
	for i, day := range days {
		args[i] = day
	}
	from := `(SELECT id FROM old.flights WHERE source_day IN (?` + strings.Repeat(",?", len(days)-1) + `))`
	for _, copying := range []string{
		`INSERT INTO flights SELECT * FROM old.flights WHERE id IN ` + from,
		`INSERT INTO tracks SELECT * FROM old.tracks WHERE flight_id IN ` + from,
		`INSERT INTO flight_cells SELECT * FROM old.flight_cells WHERE flight_id IN ` + from,
	} {
		if _, err := f.db.ExecContext(ctx, copying, args...); err != nil {
			return fmt.Errorf("keep the days already recorded: %w", err)
		}
	}
	if _, err := f.db.ExecContext(ctx, `INSERT OR IGNORE INTO profiles SELECT * FROM old.profiles`); err != nil {
		return err
	}
	_, err := f.db.ExecContext(ctx, `DETACH DATABASE old`)
	return err
}

func (f *file) writeProfiles(ctx context.Context) error {
	for b, t := range f.profiles {
		if t.samples < minSamples {
			continue
		}
		if _, err := f.tx.ExecContext(ctx, `INSERT INTO profiles (icao_type, phase, band_ft, gs_kts, vs_fpm, samples)
			VALUES (?, ?, ?, ?, ?, ?)`, b.icaoType, b.phase, b.ft, median(t.gsKts, t.samples), median(t.vsFPM, t.samples),
			t.samples); err != nil {
			return err
		}
	}
	return nil
}

// median is the middle of n counted figures.
func median(counted map[int]int, n int) int {
	at := func(rank int) int {
		for _, figure := range slices.Sorted(maps.Keys(counted)) {
			if rank -= counted[figure]; rank < 0 {
				return figure
			}
		}
		return 0
	}
	return whole(float64(at((n-1)/2)+at(n/2)) / 2)
}

// finish says what the file holds and closes it.
func (f *file) finish(ctx context.Context, source string) error {
	var days sql.NullString
	var flights, routed int
	if err := f.db.QueryRowContext(ctx, `SELECT GROUP_CONCAT(source_day), SUM(n), SUM(routed) FROM
		(SELECT source_day, COUNT(*) AS n, COUNT(route) AS routed FROM flights GROUP BY source_day ORDER BY source_day)`,
	).Scan(&days, &flights, &routed); err != nil {
		return err
	}
	sum, err := f.sum(ctx)
	if err != nil {
		return err
	}
	for key, value := range map[string]string{
		"schema": strconv.Itoa(timetable.SchemaVersion), "built_at": time.Now().UTC().Format(time.RFC3339),
		"source_db": source, "source_days": days.String, "flights": strconv.Itoa(flights),
		"routed": strconv.Itoa(routed), "content_sha256": sum,
	} {
		if _, err := f.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?)`, key, value); err != nil {
			return err
		}
	}
	return f.db.Close()
}

// sum is a hash of every flight and its track.
func (f *file) sum(ctx context.Context) (string, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT f.id, f.callsign || ' ' || f.origin || ' ' || f.destination || ' ' ||
		COALESCE(f.route, ''), t.points_zjson FROM flights f JOIN tracks t ON t.flight_id = f.id ORDER BY f.id`)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	hash := sha256.New()
	var id int64
	var flight string
	var track sql.RawBytes
	for rows.Next() {
		if err := rows.Scan(&id, &flight, &track); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(hash, "%d %s\n", id, flight)
		_, _ = io.Writer(hash).Write(track)
	}
	return hex.EncodeToString(hash.Sum(nil)), rows.Err()
}

// discard gives up a file that will not be used.
func (f *file) discard() error {
	if f.tx != nil {
		_ = f.tx.Rollback()
	}
	_ = f.db.Close()
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
