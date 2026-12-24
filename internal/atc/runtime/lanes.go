package runtime

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Holder keeps entries a consumer is working on from looking abandoned.
//
// Stale reclaim exists for a console that died holding work. It cannot tell
// that from one still working, and a controller's turn now spends most of its
// life waiting on the model: forty to ninety seconds against a thirty-second
// claim. The other console took the turn back and ran it again, the model was
// asked everything twice, every answer came slower, and more turns crossed the
// line — and two consoles committing one turn is also how a pilot was told
// "negative" about an instruction issued after they spoke. So a consumer
// renews its claim on what it holds while it works, and a console that has
// actually stopped still loses its work after ClaimIdle, as before. An entry
// waiting its turn behind its own flight is held too: it is this console's,
// and it has not been abandoned.
type Holder interface {
	Hold(ctx context.Context, stream, group, consumer string, entryIDs ...string) error
}

// A flight's inputs are decided one at a time and in the order they arrived;
// two flights' are not decided in turn.
//
// A role's worker used to take every input in its stream one after another,
// so whatever one flight was waiting on, every flight on that role waited on
// too. Mostly that is the model, and the call that reasons about a question
// takes far longer than any other: one garbled "Arrivals, Arrivals, Arrivals"
// stood a pilot by at Toronto, the answer was worked out for five minutes, and
// Ground answered nobody until it was — 135 inputs behind it. A flight's state
// is its own and is committed by compare-and-set, and two consoles already
// decide different flights' inputs side by side, so one console doing the
// same is no new kind of concurrency. Within one flight the order stands,
// because routing releases a pilot's turns in the order they were spoken.
//
// MaxInFlight bounds what one console has claimed and not finished, so a
// console that is slow does not sit on work another could take.
type lanes struct {
	worker  *Worker
	ctx     context.Context
	limit   int
	mu      sync.Mutex
	queued  map[string][]queuedInput
	busy    map[string]bool
	held    map[string]bool
	freed   chan struct{}
	err     error
	running sync.WaitGroup
	renewal chan struct{}
	// left is what the lanes let go of unfinished when they stopped.
	left []string
}

func (w *Worker) lanes(ctx context.Context) *lanes {
	l := &lanes{
		worker: w, ctx: ctx, limit: w.config.MaxInFlight,
		queued: map[string][]queuedInput{}, busy: map[string]bool{},
		held: map[string]bool{}, freed: make(chan struct{}, 1),
		renewal: make(chan struct{}),
	}
	go l.renew()
	return l
}

// room is how many more entries this console may claim, waiting up to wait
// for some to finish when it may claim none.
func (l *lanes) room(ctx context.Context, wait time.Duration) int64 {
	free := func() int64 {
		l.mu.Lock()
		defer l.mu.Unlock()
		return int64(l.limit - len(l.held))
	}
	room := free()
	if room <= 0 && wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-l.freed:
		case <-timer.C:
		case <-ctx.Done():
		}
		room = free()
	}
	if room <= 0 {
		return 0
	}
	return min(room, l.worker.config.BatchSize)
}

func (l *lanes) dispatch(deliveries []event.Delivery) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, delivery := range deliveries {
		if l.held[delivery.EntryID] {
			// Already here: a claim that lapsed and came back to the
			// console holding it.
			continue
		}
		l.held[delivery.EntryID] = true
		key := laneOf(delivery)
		l.queued[key] = insertInOrder(l.queued[key], queuedInput{Delivery: delivery, report: positionReport(delivery)})
		if l.busy[key] {
			continue
		}
		l.busy[key] = true
		l.running.Add(1)
		go l.work(key)
	}
}

// queuedInput is one claimed input waiting in its flight's lane, and whether
// it is an ordinary position report.
type queuedInput struct {
	event.Delivery
	report bool
}

// positionReport is whether an input is the ordinary world change, the
// aircraft having moved: a snapshot of where it is, which the next one
// replaces whole.
func positionReport(delivery event.Delivery) bool {
	if delivery.Event.Type != event.TypeControllerInput {
		return false
	}
	var input struct {
		Kind       contract.InputKind `json:"kind"`
		WorldEvent *struct {
			Kind string `json:"kind"`
		} `json:"world_event"`
	}
	if json.Unmarshal(delivery.Event.Payload, &input) != nil {
		return false
	}
	return input.Kind == contract.InputWorldChanged && input.WorldEvent != nil &&
		input.WorldEvent.Kind == contract.WorldPositionReport
}

// newestReport is the next input a lane decides, and the position reports it
// supersedes: a run of reports at the head of the queue is decided as its
// newest, because each is a snapshot and the newest says everything the
// others did. Anything else in the lane keeps its place, and so does the
// report just before it, so a transcript, a coordination or a timer is still
// decided against the world as it was when it arrived.
//
// It matters only when a flight's lane has fallen behind. A report every two
// seconds behind a slow decision filled a console's claim with one aircraft:
// into Montreal Centre on 28 November two AI aircraft held 60 of its 64,
// Centre fell six minutes behind, and a pilot's check-in went unanswered.
func newestReport(queue []queuedInput) (queuedInput, []queuedInput) {
	run := 0
	for run+1 < len(queue) && queue[run].report && queue[run+1].report {
		run++
	}
	superseded := make([]queuedInput, run)
	copy(superseded, queue[:run])
	return queue[run], superseded
}

// supersede acknowledges position reports a newer one replaced, undecided.
// Nothing was committed for them, so there is nothing to recover: a console
// that dies before acknowledging one sees it again and decides it, which is
// what would have happened without this.
func (w *Worker) supersede(ctx context.Context, superseded []queuedInput) error {
	for _, skipped := range superseded {
		if err := w.stream.Ack(ctx, w.input, w.group, skipped.EntryID); err != nil {
			return err
		}
	}
	if len(superseded) > 0 {
		slog.Default().Debug("position reports superseded by a newer one",
			"role", w.config.Role, "flight_id", superseded[0].Event.FlightID, "count", len(superseded))
	}
	return nil
}

// laneOf is the flight an input is about. An envelope that names none is a
// lane of its own rather than everybody's.
func laneOf(delivery event.Delivery) string {
	if flightID := delivery.Event.FlightID; flightID != "" {
		return "flight:" + flightID
	}
	return "entry:" + delivery.EntryID
}

func (l *lanes) work(key string) {
	defer l.running.Done()
	for {
		l.mu.Lock()
		queue := l.queued[key]
		if len(queue) == 0 || l.ctx.Err() != nil || l.err != nil {
			// Anything still queued stays pending in the stream, and comes
			// back by stale reclaim, to this console or another.
			for _, left := range queue {
				delete(l.held, left.EntryID)
				l.left = append(l.left, left.EntryID)
			}
			delete(l.queued, key)
			delete(l.busy, key)
			l.mu.Unlock()
			return
		}
		next, superseded := newestReport(queue)
		delivery := next.Delivery
		l.mu.Unlock()

		if len(superseded) > 0 {
			// Let the replaced reports go before waiting for this one's turn,
			// not after. Another console waiting its turn on this flight sees
			// them in the pending list as earlier inputs still being decided
			// here, and if it holds a report this lane in turn waits on, the
			// two consoles wait on each other until the order wait gives up.
			// On 2 December Ground at Minneapolis fell an hour behind that
			// way, and a pilot's menu on its channel never came. The newer
			// report replaces them whatever happens next.
			l.letGo(key, superseded)
			continue
		}

		if !l.inTurn(key, delivery) {
			// Stopping, or an earlier input of this flight has just reached
			// this lane and goes first.
			continue
		}
		l.mu.Lock()
		l.queued[key] = without(l.queued[key], map[string]bool{delivery.EntryID: true})
		l.mu.Unlock()

		err := l.worker.Process(l.ctx, delivery)

		l.mu.Lock()
		delete(l.held, delivery.EntryID)
		if err != nil && l.ctx.Err() != nil {
			// Stopped in the middle of it.
			l.left = append(l.left, delivery.EntryID)
		}
		if err != nil && l.err == nil && l.ctx.Err() == nil {
			l.err = err
		}
		l.mu.Unlock()
		select {
		case l.freed <- struct{}{}:
		default:
		}
	}
}

// letGo acknowledges position reports a newer one in the lane replaced, and
// takes them out of the lane and the claim.
func (l *lanes) letGo(key string, superseded []queuedInput) {
	err := l.worker.supersede(l.ctx, superseded)
	dropped := make(map[string]bool, len(superseded))
	for _, skipped := range superseded {
		dropped[skipped.EntryID] = true
	}
	l.mu.Lock()
	if err == nil {
		l.queued[key] = without(l.queued[key], dropped)
		for _, skipped := range superseded {
			delete(l.held, skipped.EntryID)
		}
	} else if l.err == nil && l.ctx.Err() == nil {
		l.err = err
	}
	l.mu.Unlock()
	select {
	case l.freed <- struct{}{}:
	default:
	}
}

// without is a lane's queue less the inputs named. The queue may have gained
// inputs, anywhere in it, while the lane waited its turn.
func without(queue []queuedInput, drop map[string]bool) []queuedInput {
	kept := queue[:0:0]
	for _, queued := range queue {
		if !drop[queued.EntryID] {
			kept = append(kept, queued)
		}
	}
	return kept
}

// unfinished is every input the lanes let go of without finishing, once they
// have all stopped.
func (l *lanes) unfinished() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.left...)
}

func (l *lanes) failed() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

func (l *lanes) wait() {
	l.running.Wait()
	<-l.renewal
}

func (l *lanes) renew() {
	defer close(l.renewal)
	w := l.worker
	holder, ok := w.stream.(Holder)
	if !ok {
		return
	}
	every := w.config.ClaimIdle / 3
	if every <= 0 {
		every = time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-ticker.C:
		}
		l.mu.Lock()
		ids := make([]string, 0, len(l.held))
		for id := range l.held {
			ids = append(ids, id)
		}
		l.mu.Unlock()
		if len(ids) == 0 {
			continue
		}
		// Best effort: a renewal that fails leaves the old behaviour,
		// which is a duplicate turn rather than a lost one.
		_ = holder.Hold(l.ctx, w.input, w.group, w.config.Consumer, ids...)
	}
}
