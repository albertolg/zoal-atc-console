// Command timetable makes the file of real airline traffic the console flies:
// recorded days from adsb.lol, routed against an X-Plane installation's
// navdata. It runs offline from the console, which reads the file when it
// starts.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/x-z7a/zoal-atc-console/internal/timetable/build"
)

func main() {
	home, _ := os.UserHomeDir()
	xplane := flag.String("xplane", filepath.Join(home, "X-Plane 12"),
		"X-Plane installation the routes are read from; a cycle in its Custom Data wins over the one it shipped with")
	out := flag.String("out", "timetable.sqlite", "timetable to make, or to add days to")
	days := flag.Int("days", 1, "how many of the newest days to record, 1 to 7, some 3.5 GB of download each; those already there are left")
	date := flag.String("date", "", "record this one day instead, YYYY-MM-DD, again if it is already there")
	workers := flag.Int("workers", 0, "traces read at once; 0 is half the processors")
	flag.Parse()

	request := build.Request{Days: *days}
	if *date != "" {
		request = build.Request{Date: *date}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	builder, err := build.New(*xplane, *out, &build.AdsbLol{}, build.Config{Workers: *workers}, slog.Default())
	if err == nil {
		err = builder.Build(ctx, request)
	}
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "timetable: %v\n", err)
		os.Exit(1)
	}
}
