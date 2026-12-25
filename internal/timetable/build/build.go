// Package build makes the timetable the console flies, offline: cmd/timetable
// runs it, and the console only reads what it wrote.
//
// A day of the world's ADS-B, as adsb.lol publishes it (ODbL 1.0), is read as
// it downloads: each aircraft's trace is cut into flights where it was on the
// ground, and each flight is given the runways, SID, STAR and route its track
// flew by an X-Plane installation's own navdata. The navdata is licensed to
// whoever installed it, so only the timetable is ever passed on.
//
// A day replaces the one the timetable had for that weekday and leaves the
// others, so a week is seven days recorded one after another.
package build

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Archive is where recorded days come from.
type Archive interface {
	// Open starts reading a day, or answers ErrNotPublished.
	Open(ctx context.Context, day time.Time) (Recording, error)
}

// Config is what a Builder may be given.
type Config struct {
	// Workers is how many traces are read at once. Zero is half the
	// processors.
	Workers int
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

const (
	// week is as many days as a timetable flies.
	week = 7
	// lookBack is how many days before yesterday the newest published one is
	// looked for.
	lookBack = 7
	// reportEvery is how often a build says how far it has got.
	reportEvery = 15 * time.Second
)

// ErrRequest is a build that cannot be asked for.
var ErrRequest = errors.New("not a build")

// Request is which days to record.
type Request struct {
	// Days is how many of the newest published days, 1 to 7. Those the
	// timetable already has are left as they are.
	Days int
	// Date is one day, YYYY-MM-DD, recorded again if the timetable has it.
	Date string
}

func (r *Request) check() error {
	if r.Date != "" {
		if _, err := time.Parse(time.DateOnly, r.Date); err != nil || r.Days != 0 {
			return fmt.Errorf("%w: a date is YYYY-MM-DD, without days", ErrRequest)
		}
		return nil
	}
	if r.Days < 1 || r.Days > week {
		return fmt.Errorf("%w: days is 1 to %d", ErrRequest, week)
	}
	return nil
}

// Builder records days into the timetable at one path.
type Builder struct {
	xplane  string
	path    string
	archive Archive
	cfg     Config
	log     *slog.Logger
}

// New builds the timetable at path from an archive, with the navdata of the
// X-Plane installation at xplane.
func New(xplane, path string, archive Archive, cfg Config, log *slog.Logger) (*Builder, error) {
	if path == "" || archive == nil {
		return nil, errors.New("timetable build: a path and an archive are required")
	}
	if cfg.Workers <= 0 {
		cfg.Workers = max(1, runtime.NumCPU()/2)
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Builder{xplane: xplane, path: path, archive: archive, cfg: cfg, log: log}, nil
}

// Build records what is asked for and returns when it is done. Each day is in
// the timetable as soon as it is recorded, so one that fails loses only itself.
func (b *Builder) Build(ctx context.Context, request Request) error {
	if err := request.check(); err != nil {
		return err
	}
	have, _, err := b.recorded()
	if err != nil {
		return err
	}
	layout, err := navdata.Survey(b.xplane)
	if err != nil {
		return err
	}
	b.describe(layout)
	fields, err := loadFields(layout)
	if err != nil {
		return err
	}
	charts, err := loadCharts(layout)
	if err != nil {
		return err
	}
	if request.Date != "" {
		day, err := time.Parse(time.DateOnly, request.Date)
		if err != nil {
			return err
		}
		recording, err := b.archive.Open(ctx, day)
		if err != nil {
			return err
		}
		return b.record(ctx, day, recording, fields, charts)
	}
	yesterday := b.cfg.Now().UTC().Truncate(timetable.Day).AddDate(0, 0, -1)
	published := 0
	for back := 0; back < lookBack+request.Days && published < request.Days; back++ {
		day := yesterday.AddDate(0, 0, -back)
		if slices.Contains(have, day.Format(time.DateOnly)) {
			b.log.Info("day already recorded", "day", day.Format(time.DateOnly))
			published++
			continue
		}
		recording, err := b.archive.Open(ctx, day)
		if errors.Is(err, ErrNotPublished) {
			continue
		}
		if err != nil {
			return err
		}
		if err := b.record(ctx, day, recording, fields, charts); err != nil {
			return err
		}
		published++
	}
	if published == 0 {
		return fmt.Errorf("the last %d days: %w", lookBack+request.Days, ErrNotPublished)
	}
	return nil
}

// recorded is the days the timetable has, and those a console flies: the
// latest of each weekday. None where there is no timetable yet.
func (b *Builder) recorded() (days, flown []string, err error) {
	if _, err := os.Stat(b.path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	have, err := timetable.Open(b.path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = have.Close() }()
	for _, day := range have.Week() {
		if !slices.Contains(flown, day) && day != "" {
			flown = append(flown, day)
		}
	}
	return have.Meta().SourceDays, flown, nil
}

// describe says which navdata the routes are read from. An installed cycle
// wins over X-Plane's own, file by file.
func (b *Builder) describe(layout *navdata.Layout) {
	installed := 0
	procedures := layout.Of(navdata.KindProcedures)
	for _, source := range procedures {
		if source.Origin == navdata.OriginCustom {
			installed++
		}
	}
	cycle := navdata.ReadCycle(layout.Root)
	b.log.Info("navdata", "xplane", layout.Root, "installed_cycle", cycle.String(),
		"airports_from_it", installed, "airports_from_xplane", len(procedures)-installed)
	shipped := installed == 0
	for _, kind := range []navdata.Kind{navdata.KindFixes, navdata.KindNavaids, navdata.KindAirways} {
		source, found := layout.First(kind)
		shipped = shipped || found && source.Origin != navdata.OriginCustom
	}
	if shipped {
		b.log.Warn("some routes will be read from the navdata X-Plane ships, which can be years old; " +
			"install a current cycle into Custom Data for up-to-date procedures")
	}
}

// record puts one day into the timetable.
func (b *Builder) record(ctx context.Context, day time.Time, recording Recording, fields *fieldIndex, charts *charts) error {
	defer func() { _ = recording.Tar.Close() }()
	name, started := day.Format(time.DateOnly), time.Now()
	b.log.Info("recording a day", "day", name, "mb", recording.Bytes>>20)
	_, flown, err := b.recorded()
	if err != nil {
		return err
	}
	kept := slices.DeleteFunc(flown, func(other string) bool {
		date, err := time.Parse(time.DateOnly, other)
		return err != nil || date.Weekday() == day.Weekday()
	})
	out, err := create(ctx, b.path)
	if err != nil {
		return fmt.Errorf("record %s: %w", name, err)
	}
	unread, err := b.fill(ctx, out, recording, fields, charts)
	if err == nil && out.flights == 0 {
		err = errors.New("no flights in it")
	}
	if err == nil {
		err = out.keep(ctx, b.path, kept)
	}
	if err == nil {
		err = out.finish(ctx, "adsb.lol")
	}
	if err == nil {
		err = os.Rename(out.path, b.path)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("record %s: %w", name, err), out.discard())
	}
	b.log.Info("day recorded", "day", name, "flights", out.flights, "routed", out.routed, "unreadable_traces", unread,
		"kept_days", kept, "took", time.Since(started).Round(time.Second), "timetable", b.path)
	return nil
}

// counted counts what is read through it.
type counted struct {
	io.Reader
	read *atomic.Int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.read.Add(int64(n))
	return n, err
}

// fill reads an archive into a file: one goroutine unpacks, the workers read
// traces, and this one writes. It answers how many traces could not be read.
func (b *Builder) fill(ctx context.Context, out *file, recording Recording, fields *fieldIndex, charts *charts) (int64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	traces, rows := make(chan []byte, b.cfg.Workers), make(chan row, 64)
	var read, unread atomic.Int64
	var working sync.WaitGroup

	working.Go(func() {
		defer close(traces)
		entries := tar.NewReader(&counted{recording.Tar, &read})
		for {
			entry, err := entries.Next()
			if err == io.EOF {
				return
			}
			var packed []byte
			if err == nil {
				if entry.Typeflag != tar.TypeReg || !isTrace(entry.Name) {
					continue
				}
				packed, err = io.ReadAll(entries)
			}
			if err != nil {
				cancel(err)
				return
			}
			select {
			case traces <- packed:
			case <-ctx.Done():
				return
			}
		}
	})
	for range b.cfg.Workers {
		working.Go(func() {
			for packed := range traces {
				t, err := readTrace(packed)
				if err != nil {
					unread.Add(1)
					continue
				}
				for _, f := range flights(t.Samples, fields) {
					r, ok := newRow(t, f, charts)
					if !ok {
						continue
					}
					select {
					case rows <- r:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	go func() {
		working.Wait()
		close(rows)
	}()
	report := time.NewTicker(reportEvery)
	defer report.Stop()
	var failed error
	for more := true; more; {
		var r row
		select {
		case r, more = <-rows:
			if !more || failed != nil {
				continue // after a failure, let the workers finish
			}
			if failed = out.add(ctx, &r); failed != nil {
				cancel(failed)
			}
		case <-report.C:
			b.log.Info("recording", "read_mb", read.Load()>>20, "of_mb", recording.Bytes>>20, "flights", out.flights)
		}
	}
	if ctx.Err() != nil {
		return unread.Load(), context.Cause(ctx)
	}
	return unread.Load(), failed
}
