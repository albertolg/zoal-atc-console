package main

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// openTimetable opens the real day's airline traffic
// (docs/architecture/traffic.md, "Where the flights come from"). A console
// told to use none flies no traffic and does everything else. One that was
// named and is missing, or is of another schema, stops the console: somebody
// asked for traffic and would be flying without it.
func (c *console) openTimetable() (*timetable.Timetable, error) {
	path := strings.TrimSpace(c.cfg.Timetable)
	if path == "" {
		c.log.Info("no timetable: the console flies no traffic")
		return nil, nil
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		c.log.Warn("timetable not found: the console flies no traffic", "path", path,
			"export_with", "make timetable")
		return nil, errors.New("timetable not found: the console flies no traffic")

	}
	opened, err := timetable.Open(path)
	if err != nil {
		c.log.Warn("timetable refused: the console flies no traffic", "path", path, "error", err)
		return nil, errors.New("timetable refused: the console flies no traffic; check the file is a timetable this console can read")
	}
	meta := opened.Meta()
	c.log.Info("timetable opened", "path", path, "flights", meta.Flights, "routed", meta.Routed,
		"source_days", meta.SourceDays, "built_at", meta.BuiltAt, "content_sha256", meta.ContentSHA256,
		"flown_by_weekday", weekLog(opened.Week()))
	if meta.Flights > 0 && meta.Routed == 0 {
		// Exported without the simulator's navdata: every AI flight files a
		// destination alone, with no departure, arrival or route (#1186).
		c.log.Warn("timetable carries no routes: AI traffic files none", "path", path,
			"export_with", "make timetable, which gives the exporter -xplane")
		return nil, errors.New("timetable carries no routes: AI traffic files none")
	}
	return opened, nil
}

// weekLog is the recorded day each weekday is flown from, as "Mon=2026-11-24".
func weekLog(week [7]string) []string {
	out := make([]string, 0, len(week))
	for i := 1; i <= 7; i++ {
		w := time.Weekday(i % 7)
		out = append(out, w.String()[:3]+"="+week[w])
	}
	return out
}
