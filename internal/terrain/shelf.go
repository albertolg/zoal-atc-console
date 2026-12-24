package terrain

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// shelfTiles is the most squares held in memory, 60 KB each with a tile in
	// it. An aircraft needs six to nine, and those near each other the same.
	shelfTiles = 512
	// shelfReaders is how many tiles are read from the scenery at once. Each
	// takes half a second of one processor and some forty megabytes.
	shelfReaders = 4
	// shelfRetry is how long a tile that could not be read is left before it
	// is tried again. The grid answers for it meanwhile.
	shelfRetry = 10 * time.Minute
)

// sheet is what is known of one square, once ready is closed. No tile and no
// error is a square the scenery does not have, which is nearly always the sea.
type sheet struct {
	ready chan struct{}
	tile  *tile
	err   error
	// retry is when a failure is worth trying again.
	retry time.Time
	// used is the shelf's count when somebody last asked, and the shelf's to
	// guard.
	used uint64
}

// stale is a failure that has been left long enough.
func (s *sheet) stale(now time.Time) bool {
	select {
	case <-s.ready:
		return s.err != nil && !now.Before(s.retry)
	default:
		return false
	}
}

// shelf is the tiles in memory, each read when it is first asked for. Whoever
// asks for one being read waits for that read, and its lock is never held
// across one.
type shelf struct {
	scenery []string
	cache   cache
	now     func() time.Time
	log     *slog.Logger
	reading chan struct{}

	mu    sync.Mutex
	asked uint64
	held  map[square]*sheet
}

// take is the sheet of every square asked for, read if need be. A caller that
// gives up stops waiting, and the read goes on for whoever asks next.
func (s *shelf) take(ctx context.Context, wanted []square) (map[square]*sheet, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	taken := make(map[square]*sheet, len(wanted))
	if len(s.scenery) == 0 {
		for _, at := range wanted {
			taken[at] = &sheet{}
		}
		return taken, nil
	}
	s.mu.Lock()
	s.asked++
	for _, at := range wanted {
		held, known := s.held[at]
		if !known || held.stale(s.now()) {
			fresh := &sheet{ready: make(chan struct{})}
			// The read is not the caller's, so it does not end with it. It is
			// one file off a disk and ends by itself.
			go s.fill(at, fresh, held)
			s.held[at], held = fresh, fresh
		}
		held.used = s.asked
		taken[at] = held
	}
	s.trim()
	s.mu.Unlock()
	for _, sheet := range taken {
		select {
		case <-sheet.ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return taken, nil
}

// trim lets go of the squares nobody has asked for in longest.
func (s *shelf) trim() {
	for len(s.held) > shelfTiles {
		var oldest square
		used := uint64(math.MaxUint64)
		for at, held := range s.held {
			if held.used < used {
				oldest, used = at, held.used
			}
		}
		delete(s.held, oldest)
	}
}

// fill reads a square onto its sheet. The one before it is there when it was
// tried and failed, and a failure is worth one warning and not one each time.
func (s *shelf) fill(at square, into, before *sheet) {
	defer close(into.ready)
	s.reading <- struct{}{}
	defer func() { <-s.reading }()
	into.tile, into.err = s.read(at)
	if into.err == nil {
		return
	}
	into.retry = s.now().Add(shelfRetry)
	level := slog.LevelWarn
	if before != nil {
		level = slog.LevelDebug
	}
	s.log.Log(context.Background(), level, "a terrain tile cannot be read; the grid minimum answers for it",
		"tile", at.String(), "error", into.err, "retry_in", shelfRetry)
}

// read is the tile for a square, off the cache or reduced from the scenery, or
// nothing where the scenery has none.
func (s *shelf) read(at square) (read *tile, err error) {
	// A damaged file is somebody else's decoder's to refuse, and one that
	// panics instead would take the console with it.
	defer func() {
		if failure := recover(); failure != nil {
			read, err = nil, fmt.Errorf("reading it panicked: %v", failure)
		}
	}()
	file, err := s.open(at)
	if file == nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	from := sourceOf(info)
	kept, err := s.cache.read(at, from)
	if err == nil {
		return kept, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		s.log.Info("a kept terrain tile is made again", "tile", at.String(), "reason", err)
	}
	began := time.Now()
	reduced, err := readScenery(file, from.Size)
	if err != nil {
		return nil, err
	}
	s.log.Debug("terrain tile read from the scenery", "tile", at.String(), "took", time.Since(began))
	if err := s.cache.write(at, from, reduced); err != nil {
		s.log.Warn("a terrain tile is not kept, and will be read from the scenery again after a restart",
			"tile", at.String(), "error", err)
	}
	return reduced, nil
}

// open is a square's tile in the first folder that has one, and nothing where
// none does. A folder that has gone, as one on a disk no longer mounted has, is
// an error: what it held is not the sea.
func (s *shelf) open(at square) (*os.File, error) {
	for _, folder := range s.scenery {
		file, err := os.Open(tilePath(folder, at))
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, fs.ErrNotExist) || !HasScenery(folder) {
			return nil, err
		}
	}
	return nil, nil
}

// tilePath is where a scenery folder has a square's tile: in a folder named for
// the ten degree square around it.
func tilePath(folder string, at square) string {
	block := square{row: at.row / 10 * 10, column: at.column / 10 * 10}
	return filepath.Join(folder, tilesFolder, block.String(), at.String()+".dsf")
}
