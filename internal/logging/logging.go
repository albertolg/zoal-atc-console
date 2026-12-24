// Package logging owns process-local operational log sinks. Runtime components
// receive a *slog.Logger and remain unaware of files or rotation.
package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
)

const (
	DefaultMaxBytes   int64 = 50 << 20
	DefaultMaxBackups       = 5
)

type Config struct {
	Path       string
	MaxBytes   int64
	MaxBackups int
}

// Sink writes readable INFO-and-above records to stdout and complete
// DEBUG-and-above JSONL records to a rotating file.
type Sink struct {
	Logger *slog.Logger
	Path   string
	file   *RotatingWriter
}

func open(cfg Config, stdout io.Writer) (*Sink, error) {
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = DefaultMaxBytes
	}
	if cfg.MaxBackups == 0 {
		cfg.MaxBackups = DefaultMaxBackups
	}
	file, err := OpenRotatingWriter(cfg.Path, cfg.MaxBytes, cfg.MaxBackups)
	if err != nil {
		return nil, err
	}
	if stdout == nil {
		stdout = io.Discard
	}
	stdoutHandler := slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	fileHandler := slog.NewJSONHandler(file, &slog.HandlerOptions{Level: slog.LevelDebug})
	return &Sink{
		Logger: slog.New(multiHandler{stdoutHandler, fileHandler}),
		Path:   cfg.Path,
		file:   file,
	}, nil
}

func (s *Sink) Close() error {
	if s == nil || s.file == nil {
		return nil
	}
	return s.file.Close()
}

type multiHandler []slog.Handler

func (m multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range m {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (m multiHandler) Handle(ctx context.Context, record slog.Record) error {
	var failures []error
	for _, handler := range m {
		if handler.Enabled(ctx, record.Level) {
			if err := handler.Handle(ctx, record.Clone()); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func (m multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make(multiHandler, len(m))
	for index, handler := range m {
		next[index] = handler.WithAttrs(attrs)
	}
	return next
}

func (m multiHandler) WithGroup(name string) slog.Handler {
	next := make(multiHandler, len(m))
	for index, handler := range m {
		next[index] = handler.WithGroup(name)
	}
	return next
}

var _ slog.Handler = multiHandler{}

// Open starts the process's log: readable INFO-and-above records on stdout
// and complete DEBUG-and-above JSONL records in the rotating file.
func Open(cfg Config) (*Sink, error) {
	return open(cfg, os.Stdout)
}
