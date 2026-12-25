package runtime

import (
	"context"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// A flight's inputs are decided in the order they were published, by every
// console together.
//
// A console's lanes order only the inputs that console holds, and a consumer
// group hands each entry to whichever console reads next. With two consoles, a
// pilot's readback could be decided on one while an earlier readback reminder
// is still being decided on the other. Compare-and-set prevents a lost write
// but does not say which went first.
//
// So before deciding an input a console asks the group whether another console
// still holds an earlier input of the same flight, and waits while one does.
// Redis keeps that pending list. A console that dies stops renewing its
// entries, which are reclaimed after ClaimIdle and decided, and the wait ends.
//
// A waiting console cannot rely on that reclaim alone. An input waiting its
// turn holds a place in the claim, and a console with a full claim claims
// nothing new, so consoles whose every place waits behind an abandoned input
// would never reclaim it. A console waiting behind an input its holder has
// stopped renewing therefore takes that one input itself, whatever its claim
// holds, and decides it first.

// PendingInput is one entry delivered to a consumer of a group and not yet
// acknowledged, and the flight it is about.
type PendingInput struct {
	EntryID  string
	Consumer string
	FlightID string
	// Idle is how long since its holder last claimed or renewed it. A
	// console renews what it holds every third of ClaimIdle, so an entry
	// idle for ClaimIdle has been abandoned or released.
	Idle time.Duration
}

// Pending lists the entries of a group delivered before entryID and not yet
// acknowledged. A stream that cannot say leaves each console ordering only
// what it holds.
type Pending interface {
	PendingBefore(ctx context.Context, stream, group, entryID string, count int64) ([]PendingInput, error)
}

// Taker claims the entries named, for this consumer, if their holder has left
// each idle for at least minIdle. Of two consoles taking one entry, one gets
// it.
type Taker interface {
	Take(ctx context.Context, stream, group, consumer string, minIdle time.Duration, entryIDs ...string) ([]event.Delivery, error)
}

const (
	// orderPoll is how often a console waiting behind another's earlier
	// input asks again.
	orderPoll = 100 * time.Millisecond
	// defaultOrderWait bounds the wait behind a console that is alive and
	// renewing its claim but never finishing. Longer than any decision is
	// allowed to take, model included.
	defaultOrderWait = 10 * time.Minute
)

// inTurn waits until no other console holds an input of this flight published
// before this one. It reports false when this console should not decide it
// now: the lane is stopping, or an earlier input of the flight has reached
// this console's own lane meanwhile and goes first.
func (l *lanes) inTurn(key string, delivery event.Delivery) bool {
	w := l.worker
	pending, ok := w.stream.(Pending)
	flight := delivery.Event.FlightID
	if !ok || flight == "" {
		return true
	}
	started := time.Now()
	waiting := ""
	for {
		if l.ctx.Err() != nil {
			return false
		}
		earlier, err := pending.PendingBefore(l.ctx, w.input, w.group, delivery.EntryID, 0)
		if err != nil {
			if l.ctx.Err() != nil {
				return false
			}
			// Fall back to ordering only what this console holds.
			slog.Default().Warn("controller input decided without checking for an earlier one on another console",
				"role", w.config.Role, "flight_id", flight, "entry_id", delivery.EntryID, "error", err)
			return true
		}
		blocked := PendingInput{}
		for _, entry := range earlier {
			if entry.FlightID != flight {
				continue
			}
			if entry.Consumer == w.config.Consumer {
				if l.queuedBefore(key, delivery.EntryID) {
					return false
				}
				// Ours and not in the lane: one this console let go of,
				// which another console or this one will reclaim.
				continue
			}
			blocked = entry
			break
		}
		if blocked.EntryID == "" {
			if waiting != "" {
				slog.Default().Info("controller input decided after an earlier one on another console",
					"role", w.config.Role, "flight_id", flight, "entry_id", delivery.EntryID,
					"after", waiting, "waited_ms", time.Since(started).Milliseconds())
			}
			return true
		}
		if l.take(key, blocked) {
			return false
		}
		if waiting == "" {
			waiting = blocked.EntryID
			slog.Default().Debug("controller input waiting for an earlier one on another console",
				"role", w.config.Role, "flight_id", flight, "entry_id", delivery.EntryID, "behind", blocked.EntryID)
		}
		if time.Since(started) > w.config.OrderWait {
			slog.Default().Warn("controller input decided out of order: an earlier one on another console never finished",
				"role", w.config.Role, "flight_id", flight, "entry_id", delivery.EntryID, "behind", blocked.EntryID,
				"waited_ms", time.Since(started).Milliseconds())
			return true
		}
		timer := time.NewTimer(orderPoll)
		select {
		case <-l.ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

// take claims an earlier input of this lane's flight that its holder has
// stopped renewing, and queues it in this lane to be decided first. It reports
// whether the lane now holds it. It deliberately ignores the claim limit,
// because a full claim is what would keep the input from ever being reclaimed.
func (l *lanes) take(key string, blocked PendingInput) bool {
	w := l.worker
	taker, ok := w.stream.(Taker)
	if !ok || w.config.ClaimIdle <= 0 || blocked.Idle < w.config.ClaimIdle {
		return false
	}
	taken, err := taker.Take(l.ctx, w.input, w.group, w.config.Consumer, w.config.ClaimIdle, blocked.EntryID)
	if err != nil {
		if l.ctx.Err() == nil {
			slog.Default().Warn("controller input not taken over from a console that stopped renewing it",
				"role", w.config.Role, "entry_id", blocked.EntryID, "holder", blocked.Consumer, "error", err)
		}
		return false
	}
	ours := taken[:0]
	for _, delivery := range taken {
		if laneOf(delivery) == key {
			ours = append(ours, delivery)
		}
	}
	if len(ours) == 0 {
		// Another console took it first, or it named another flight:
		// either way the pending list says who holds it next time round.
		l.dispatch(taken)
		return false
	}
	slog.Default().Info("controller input taken over from a console that stopped renewing it",
		"role", w.config.Role, "entry_id", blocked.EntryID, "holder", blocked.Consumer,
		"idle_ms", blocked.Idle.Milliseconds())
	l.dispatch(taken)
	return true
}

// queuedBefore is whether this console's lane holds an input published before
// entryID.
func (l *lanes) queuedBefore(key, entryID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, queued := range l.queued[key] {
		if entryBefore(queued.EntryID, entryID) {
			return true
		}
	}
	return false
}

// insertInOrder puts an input into its lane by publication order. Entries
// arrive in order from a read, but one reclaimed from a console that died can
// be older than everything already waiting.
func insertInOrder(queue []queuedInput, input queuedInput) []queuedInput {
	at := sort.Search(len(queue), func(i int) bool { return entryBefore(input.EntryID, queue[i].EntryID) })
	queue = append(queue, queuedInput{})
	copy(queue[at+1:], queue[at:])
	queue[at] = input
	return queue
}

// entryBefore orders two stream entry IDs, millisecond then sequence. An ID
// that does not parse sorts as it compares as text.
func entryBefore(a, b string) bool {
	am, as, aok := splitEntryID(a)
	bm, bs, bok := splitEntryID(b)
	if !aok || !bok {
		return a < b
	}
	if am != bm {
		return am < bm
	}
	return as < bs
}

func splitEntryID(id string) (uint64, uint64, bool) {
	ms, seq, found := strings.Cut(id, "-")
	if !found {
		return 0, 0, false
	}
	m, err := strconv.ParseUint(ms, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	s, err := strconv.ParseUint(seq, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return m, s, true
}
