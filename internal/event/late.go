package event

import (
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// lateSaidEvery is how often a worker that is behind says so.
	lateSaidEvery = 10 * time.Second
	// lateAfter is how long an entry waits on its stream before it is late.
	lateAfter = 5 * time.Second
)

// Late is what a worker has fallen behind on since it last said so. The zero
// value is ready to use.
type Late struct {
	mu     sync.Mutex
	count  int
	oldest time.Duration
	said   time.Time
}

// Note counts entries that were late, the oldest of them by this much.
func (l *Late) Note(entries int, age time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.count += entries
	l.oldest = max(l.oldest, age)
}

// Finished counts those of the entries just handled that waited too long.
func (l *Late) Finished(deliveries []Delivery, now time.Time) {
	for _, delivery := range deliveries {
		if waited := delivery.Waited(now); waited > lateAfter {
			l.Note(1, waited)
		}
	}
}

// Say logs what was counted, at most once every lateSaidEvery, and starts the
// count again.
func (l *Late) Say(now time.Time, log *slog.Logger, message string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if elapsed := now.Sub(l.said); l.count == 0 || elapsed >= 0 && elapsed < lateSaidEvery {
		return
	}
	log.Warn(message, append([]any{"reports", l.count, "oldest_ms", l.oldest.Milliseconds()}, args...)...)
	l.said, l.count, l.oldest = now, 0, 0
}

// Waited is how long ago the stream took this entry, whose ID begins with that
// moment in milliseconds. It is a real wait even where the events are a flight
// being replayed. Zero where the ID says nothing.
func (d *Delivery) Waited(now time.Time) time.Duration {
	taken, _, _ := strings.Cut(d.EntryID, "-")
	at, err := strconv.ParseInt(taken, 10, 64)
	if err != nil || at < 1e12 {
		return 0
	}
	return max(now.Sub(time.UnixMilli(at)), 0)
}
