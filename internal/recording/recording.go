// Package recording keeps every flight on disk as it is flown, so it can be
// flown again.
//
// A replay needs what the aircraft sent and what the pilot said, in order: the
// presence, the telemetry, the weather, the transcripts, the acknowledgements
// and the plan they filed. All of it passes through Redis and none of it stays
// there, because a pilot starting a new flight clears it, so it is written out
// as it arrives.
//
// There is one directory per flight session, named for when the session began
// and bounded by the pilot pressing "new flight" in the panel. Each console
// writes its own files, because a fleet splits a stream's entries between its
// instances and two processes appending to one file would race; the replay
// reads them together and puts them back in time order.
package recording

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

const ConsumerGroup = "flight-recorders"

// Recorded is each stream a recording keeps, and the file it is kept in.
//
// The first six are what a replay puts back. The controllers' outcomes are
// what the console decided, kept beside them so a recording says what was
// said as well as what was heard, and so the questions the open tier had to
// look up survive the capped streams they arrived on (Candidates). A replay
// reads its files by name and never puts these back.
var Recorded = func() map[string]string {
	recorded := map[string]string{
		gateway.PresenceStream:    "presence",
		gateway.TelemetryStream:   "telemetry",
		gateway.WeatherStream:     "weather",
		turn.CompletedStream:      "transcripts",
		gateway.DeliveryStream:    "delivery-results",
		flight.SessionEndedStream: "session-ended",
	}
	for _, role := range contract.Roles {
		recorded[atcruntime.ControllerOutcomeStream(role)] = "outcomes"
	}
	return recorded
}()

// PlanFile is the plan the pilot filed, as the console held it.
const PlanFile = "flight-plan.json"

// Sessions says when the session holding an event began, and starts a new one.
type Sessions interface {
	Began(ctx context.Context, flightID string, at time.Time) (time.Time, error)
	Ended(ctx context.Context, flightID string, at time.Time) error
}

// Plans is the filed plan for a flight.
type Plans interface {
	Get(ctx context.Context, flightID string) (flightplan.Plan, bool, error)
}

type WorkerConfig struct {
	// Dir is where recordings go, one directory per flight session.
	Dir string
	// Keep is how many flight sessions are kept: when a new one begins, the
	// oldest beyond this many are removed. Zero keeps every one.
	Keep     int
	Consumer string
	event.Pace
}

type Worker struct {
	sessions Sessions
	plans    Plans
	stream   event.Stream
	config   WorkerConfig
	log      *slog.Logger
	streams  []string
	late     event.Late
}

func NewWorker(sessions Sessions, plans Plans, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if sessions == nil || stream == nil {
		return nil, errors.New("recording: sessions and an event stream are required")
	}
	if strings.TrimSpace(cfg.Dir) == "" {
		return nil, errors.New("recording: a directory is required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, errors.New("recording: worker consumer is required")
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("recording: %w", err)
	}
	// The streams are read in turn, and a pass waits a moment on each quiet one,
	// so a busy one is read by the hundred.
	cfg.Pace = cfg.Pace.Or(512)
	if log == nil {
		log = slog.Default()
	}
	streams := make([]string, 0, len(Recorded))
	for _, name := range []string{gateway.PresenceStream, gateway.TelemetryStream,
		gateway.WeatherStream, turn.CompletedStream, gateway.DeliveryStream, flight.SessionEndedStream} {
		streams = append(streams, name)
	}
	for _, role := range contract.Roles {
		streams = append(streams, atcruntime.ControllerOutcomeStream(role))
	}
	worker := &Worker{sessions: sessions, plans: plans, stream: stream, config: cfg, log: log, streams: streams}
	worker.prune("")
	return worker, nil
}

func (w *Worker) Run(ctx context.Context) error {
	pace := w.config.Pace
	pace.ReadBlock /= time.Duration(len(w.streams))
	subscriptions := make([]event.Subscription, 0, len(w.streams))
	for _, stream := range w.streams {
		subscriptions = append(subscriptions, event.Subscription{
			Stream: stream, Group: ConsumerGroup, Consumer: w.config.Consumer, Pace: pace,
		})
	}
	return event.FollowEach(ctx, w.stream, subscriptions, func(from event.Subscription) event.Handler {
		return func(ctx context.Context, deliveries []event.Delivery) error {
			return w.processAll(ctx, from.Stream, deliveries)
		}
	})
}

// processAll writes what is to be recorded, one at a time and in order, and
// acknowledges the rest together: with the console flying its own aircraft,
// nearly everything is the rest.
func (w *Worker) processAll(ctx context.Context, stream string, deliveries []event.Delivery) error {
	var passed []string
	for _, delivery := range deliveries {
		if !recordable(stream, delivery.Event) {
			passed = append(passed, delivery.EntryID)
			continue
		}
		if err := w.Process(ctx, stream, delivery); err != nil {
			return errors.Join(err, w.acknowledge(ctx, stream, passed))
		}
	}
	if err := w.acknowledge(ctx, stream, passed); err != nil {
		return err
	}
	now := time.Now()
	w.late.Finished(deliveries, now)
	w.late.Say(now, w.log, "flight recordings are behind: events waited to be written")
	return nil
}

func (w *Worker) acknowledge(ctx context.Context, stream string, entries []string) error {
	if len(entries) == 0 {
		return nil
	}
	return w.stream.Ack(ctx, stream, ConsumerGroup, entries...)
}

// recordable is whether an event belongs in a recording: one about a flight a
// person flies. An aircraft the console flies follows the timetable, so there is
// nothing to record, and its sessions would push real pilots' recordings out of
// the Keep.
func recordable(stream string, envelope event.Envelope) bool {
	_, recorded := Recorded[stream]
	flightID := flightOf(envelope)
	return recorded && flightID != "" && !flight.Simulated(flightID)
}

// Process writes one event into its flight's recording.
//
// An event naming no flight, or an aircraft the console flies itself, is
// acknowledged and dropped. A write that fails is left unacknowledged, so this
// console or another writes it on the next pass.
func (w *Worker) Process(ctx context.Context, stream string, delivery event.Delivery) error {
	envelope := delivery.Event
	if !recordable(stream, envelope) {
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}
	flightID, name := flightOf(envelope), Recorded[stream]
	at := envelope.OccurredAt
	var ended *flight.SessionEnded
	if stream == flight.SessionEndedStream {
		var payload flight.SessionEnded
		if err := json.Unmarshal(envelope.Payload, &payload); err == nil && !payload.At.IsZero() {
			at = payload.At
		}
		ended = &payload
		// The end belongs to the session it ends, so it is filed just before it.
		at = at.Add(-time.Millisecond)
	}
	dir, err := w.session(ctx, flightID, at)
	if err != nil {
		return err
	}
	if err := w.append(dir, name, envelope); err != nil {
		return err
	}
	if name == "transcripts" {
		w.keepPlan(ctx, dir, flightID)
	}
	if ended != nil {
		w.keepPlan(ctx, dir, flightID)
		if err := w.sessions.Ended(ctx, flightID, at.Add(time.Millisecond)); err != nil {
			return err
		}
		w.log.Info("flight recording closed", "flight_id", flightID, "dir", dir)
	}
	return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
}

// session is the directory holding everything from the session `at` falls in.
func (w *Worker) session(ctx context.Context, flightID string, at time.Time) (string, error) {
	began, err := w.sessions.Began(ctx, flightID, at)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(w.config.Dir, Name(began, flightID))
	if _, err := os.Stat(dir); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("recording: %w", err)
	}
	w.prune(dir)
	return dir, nil
}

// sessionName is a directory this worker made: when a session began and whose
// flight it was (Name). Nothing else in the directory is ever removed.
var sessionName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-\d{6}-[0-9A-Za-z]+$`)

// prune removes the oldest flight sessions beyond Keep. A recording's name
// begins with when it began, so the names sort oldest first. The session being
// written is never removed, and a failure costs only the space it would have
// freed.
func (w *Worker) prune(current string) {
	if w.config.Keep <= 0 {
		return
	}
	entries, err := os.ReadDir(w.config.Dir)
	if err != nil {
		w.log.Warn("recordings not pruned", "dir", w.config.Dir, "error", err)
		return
	}
	var sessions []string
	for _, entry := range entries {
		if entry.IsDir() && sessionName.MatchString(entry.Name()) {
			sessions = append(sessions, entry.Name())
		}
	}
	sort.Strings(sessions)
	for len(sessions) > w.config.Keep {
		oldest := filepath.Join(w.config.Dir, sessions[0])
		sessions = sessions[1:]
		if oldest == current {
			continue
		}
		if err := os.RemoveAll(oldest); err != nil {
			w.log.Warn("old recording not removed", "dir", oldest, "error", err)
			continue
		}
		w.log.Info("old recording removed", "dir", oldest, "keep", w.config.Keep)
	}
}

// Name is a recording's directory: when the session began, in UTC, and whose
// flight it was, so two pilots starting in the same second do not share one.
func Name(began time.Time, flightID string) string {
	short := flightID
	if len(short) > 6 {
		short = short[:6]
	}
	return began.UTC().Format("2006-01-02-150405") + "-" + short
}

func (w *Worker) append(dir, name string, envelope event.Envelope) error {
	line, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("recording: encode %s: %w", envelope.ID, err)
	}
	path := filepath.Join(dir, name+"."+w.config.Consumer+".jsonl")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("recording: %w", err)
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("recording: write %s: %w", path, err)
	}
	return file.Close()
}

// keepPlan writes the filed plan the first time the session has one. A plan
// is fetched when the pilot opens the panel, which is after the first events
// arrive, so it is looked for again on every transcript until it is there.
func (w *Worker) keepPlan(ctx context.Context, dir, flightID string) {
	if w.plans == nil {
		return
	}
	path := filepath.Join(dir, PlanFile)
	if _, err := os.Stat(path); err == nil {
		return
	}
	plan, found, err := w.plans.Get(ctx, flightID)
	if err != nil || !found {
		return
	}
	body, err := json.Marshal(plan)
	if err != nil {
		return
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		w.log.Warn("flight plan not recorded", "flight_id", flightID, "error", err)
	}
}

// flightOf is the flight an event is about. Most carry it on the envelope; a
// few only in the payload.
func flightOf(envelope event.Envelope) string {
	if id := strings.TrimSpace(envelope.FlightID); id != "" {
		return id
	}
	// Weather names it inside the identity of the connection that sent it.
	// Without the weather a replay has no runway in use.
	var payload struct {
		FlightID string `json:"flight_id"`
		Identity struct {
			FlightID string `json:"flight_id"`
		} `json:"identity"`
	}
	if json.Unmarshal(envelope.Payload, &payload) == nil {
		if id := strings.TrimSpace(payload.FlightID); id != "" {
			return id
		}
		return strings.TrimSpace(payload.Identity.FlightID)
	}
	return ""
}
