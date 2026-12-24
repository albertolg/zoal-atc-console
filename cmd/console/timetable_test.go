package main

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// The timetable is opened from the configured path and nothing else: #1286
// read the instance name instead, and every console since flew no traffic and
// let no aircraft go.
func TestOpenTimetableReadsTheConfiguredPath(t *testing.T) {
	var logged bytes.Buffer
	missing := filepath.Join(t.TempDir(), "timetable.sqlite")
	c := &console{
		cfg: config{Instance: "console-a", Timetable: missing},
		log: slog.New(slog.NewTextHandler(&logged, nil)),
	}
	if _, err := c.openTimetable(); err == nil {
		t.Fatal("a missing timetable opened")
	}
	if !strings.Contains(logged.String(), missing) {
		t.Fatalf("looked somewhere other than %s: %s", missing, logged.String())
	}
	if strings.Contains(logged.String(), "path=console-a") {
		t.Fatalf("looked for the timetable at the instance name: %s", logged.String())
	}
}

// A console told to use no timetable flies no traffic and still starts.
func TestNoTimetableIsNotAFailure(t *testing.T) {
	c := &console{cfg: config{}, log: slog.New(slog.DiscardHandler)}
	day, err := c.openTimetable()
	if err != nil || day != nil {
		t.Fatalf("no timetable opened %v: %v", day, err)
	}
}
