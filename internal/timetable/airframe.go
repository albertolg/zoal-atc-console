package timetable

import (
	"context"
	"fmt"
	"time"
)

// Airframe names the aircraft that flew a flight: the address it broadcast, or its
// registration where none was read. Empty where neither was, and then nobody can
// say which of the day's flights are the same aircraft's.
func (f *Flight) Airframe() string {
	switch {
	case f.ModeS != 0:
		return fmt.Sprintf("hex:%06x", f.ModeS)
	case f.Registration != "":
		return "registration:" + f.Registration
	}
	return ""
}

// Flight is one flight by its ID, false where the file has none.
func (t *Timetable) Flight(ctx context.Context, id int64) (Flight, bool, error) {
	return t.one(ctx, `f.id = ?`, id)
}

// NextFlight is the flight the aircraft of f flies next, from whichever airport,
// and when it takes off: the first by the same airframe from landed on, which is
// when f lands on the date it is flown. It looks to the end of the next date, each
// date read from the day it is flown from. False where the aircraft has none, or
// nobody recorded which it is.
func (t *Timetable) NextFlight(ctx context.Context, f Flight, landed time.Time) (Flight, time.Time, bool, error) {
	same, airframe := `lower(f.hex) = ?`, any(fmt.Sprintf("%06x", f.ModeS))
	if f.ModeS == 0 {
		if f.Registration == "" {
			return Flight{}, time.Time{}, false, nil
		}
		same, airframe = `f.registration = ?`, f.Registration
	}
	for _, date := range []time.Time{midnight(landed), midnight(landed).AddDate(0, 0, 1)} {
		day := t.DayFor(date)
		if day == "" {
			continue
		}
		next, found, err := t.one(ctx, `f.source_day = ? AND f.takeoff_s >= ? AND `+same+` ORDER BY f.takeoff_s, f.id LIMIT 1`,
			day, seconds(landed, date), airframe)
		if err != nil || found {
			return next, date.Add(next.Takeoff), found, err
		}
	}
	return Flight{}, time.Time{}, false, nil
}

// one is the first flight a condition finds.
func (t *Timetable) one(ctx context.Context, where string, args ...any) (Flight, bool, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT `+columns+` FROM flights f WHERE `+where, args...)
	if err != nil {
		return Flight{}, false, err
	}
	defer func() { _ = rows.Close() }()
	found, err := scanFlights(rows)
	if err != nil || len(found) == 0 {
		return Flight{}, false, err
	}
	return found[0], true, nil
}
