package logging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// RotatingWriter is a concurrency-safe size-bounded file writer. Rotation is
// local process infrastructure; every console sharing a filesystem must use a
// distinct path.
type RotatingWriter struct {
	mu         sync.Mutex
	path       string
	maxBytes   int64
	maxBackups int
	file       *os.File
	size       int64
	closed     bool
}

func OpenRotatingWriter(path string, maxBytes int64, maxBackups int) (*RotatingWriter, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "." || path == "" {
		return nil, errors.New("logging: log file path is required")
	}
	if maxBytes <= 0 {
		return nil, errors.New("logging: maximum file size must be positive")
	}
	if maxBackups < 0 {
		return nil, errors.New("logging: backup count cannot be negative")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("logging: create log directory: %w", err)
	}

	w := &RotatingWriter{path: path, maxBytes: maxBytes, maxBackups: maxBackups}
	if err := w.open(false); err != nil {
		return nil, err
	}
	return w, nil
}

// Write appends one record, rotating first where it would not fit.
//
// A rotation that fails does not cost the record or the ones after it: the
// writer goes on with the file it has, over its size, and tries again once
// another file's worth has been written. Trying on every record would push a
// backup out each time.
func (w *RotatingWriter) Write(body []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, errors.New("logging: write to closed log")
	}
	if w.file != nil && w.size > 0 && w.size+int64(len(body)) > w.maxBytes {
		// A rotation that failed leaves no file open.
		_ = w.rotate()
	}
	if w.file == nil {
		if err := w.open(false); err != nil {
			return 0, err
		}
		w.size = 0
	}
	written, err := w.file.Write(body)
	w.size += int64(written)
	return written, err
}

func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

func (w *RotatingWriter) rotate() error {
	// Gone whatever Close answers: a file that failed to close is not one to
	// write to again.
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return fmt.Errorf("logging: close before rotation: %w", err)
	}

	if w.maxBackups == 0 {
		if err := os.Remove(w.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("logging: remove full log: %w", err)
		}
	} else {
		_ = os.Remove(rotatedPath(w.path, w.maxBackups))
		for index := w.maxBackups - 1; index >= 1; index-- {
			from, to := rotatedPath(w.path, index), rotatedPath(w.path, index+1)
			if err := os.Rename(from, to); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("logging: shift backup %d: %w", index, err)
			}
		}
		if err := os.Rename(w.path, rotatedPath(w.path, 1)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("logging: rotate active log: %w", err)
		}
	}
	return w.open(true)
}

func (w *RotatingWriter) open(truncate bool) error {
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if truncate {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}
	file, err := os.OpenFile(w.path, flags, 0o644)
	if err != nil {
		return fmt.Errorf("logging: open %s: %w", w.path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("logging: stat %s: %w", w.path, err)
	}
	w.file, w.size = file, info.Size()
	return nil
}

func rotatedPath(path string, index int) string {
	extension := filepath.Ext(path)
	stem := strings.TrimSuffix(path, extension)
	return stem + "." + strconv.Itoa(index) + extension
}

var _ io.WriteCloser = (*RotatingWriter)(nil)
