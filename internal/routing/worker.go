package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

const (
	ConsumerGroup    = "routing-workers"
	DeadLetterStream = "routing-dead-letter"
)

// Flights supplies the world facts an input carries. Routing reads them; it
// never writes them.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

// Handoffs says which role a flight was last handed to. It is optional:
// without it a channel two roles share is answered by the earlier link in the
// control chain, as it always was.
type Handoffs interface {
	HandedTo(ctx context.Context, flightID string) (contract.Role, bool, error)
	// HandedContact reads the position and channel the pilot was last given.
	HandedContact(ctx context.Context, flightID string) (stationID string, channel contract.FrequencyHz, err error)
	// WorkedStations is every position a controller has worked this flight
	// from: who holds it, role by role.
	WorkedStations(ctx context.Context, flightID string) ([]string, error)
}

// WorkerConfig configures one routing worker.
type WorkerConfig struct {
	Consumer string
	event.Pace
	GapTolerance  time.Duration
	SweepInterval time.Duration
	Now           func() time.Time

	// Handoffs lets a channel two roles share be answered by the role the
	// pilot was sent to. Optional.
	Handoffs Handoffs
	// Menus lets a press of a call two seats on one channel both offered
	// reach the seat being called (SameCall). Optional: without it a press
	// reaches the seat whose button it was, as it always has.
	Menus OfferedMenus
}

// Worker assigns each completed transcript to exactly one controller.
//
// It performs no interpretation. What the pilot meant is the controller's to
// decide; all that happens here is choosing which controller was being spoken
// to, and putting the words in front of them in the order they were said.
type Worker struct {
	directory *Directory
	sequencer Sequencer
	flights   Flights
	world     surveillance.PictureSource
	handoffs  Handoffs
	menus     OfferedMenus
	stream    event.Stream
	config    WorkerConfig
	log       *slog.Logger
	sweptAt   time.Time
}

// NewWorker builds the assignment worker. World may be nil, in which case a
// controller is given the pilot's ownship and no traffic.
func NewWorker(directory *Directory, sequencer Sequencer, flights Flights, world surveillance.PictureSource, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if directory == nil || sequencer == nil || flights == nil || stream == nil {
		return nil, fmt.Errorf("routing: station directory, sequencer, flights and event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("routing: worker consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(32)
	if cfg.GapTolerance <= 0 {
		cfg.GapTolerance = DefaultGapTolerance
	}
	if cfg.SweepInterval <= 0 {
		cfg.SweepInterval = 5 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{
		directory: directory, sequencer: sequencer, flights: flights, world: world,
		handoffs: cfg.Handoffs, menus: cfg.Menus, stream: stream, config: cfg, log: log,
	}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	if err := w.stream.EnsureGroup(ctx, MenuRequestStream, ConsumerGroup); err != nil {
		return err
	}
	if err := w.stream.EnsureGroup(ctx, turn.DeadLetterStream, ConsumerGroup); err != nil {
		return err
	}
	return (&event.Subscription{
		Stream: turn.CompletedStream, Group: ConsumerGroup,
		Consumer: w.config.Consumer, Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Process), w.refusals, w.menuRequests, w.sweep)
}

// refusals releases the ordinals of turns that will never be transcribed.
//
// A gap in the run is ordinary while a turn is still being worked on, and worth
// waiting through: transcription finishes out of order. A gap left by a turn
// that was refused outright is not — nothing will ever fill it — and waiting
// the full tolerance for it makes the pilot serve a timeout for a failure the
// console already knew about. Observed in the sim as a typed transmission
// answered thirty-five seconds after it was sent.
//
// Read rather than consumed with authority: this is the same dead-letter
// stream an operator reads, and releasing a gap must not remove the evidence.
// The entries are acknowledged by this group alone.
func (w *Worker) refusals(ctx context.Context) error {
	// A short block, never zero: zero is *wait forever* to Redis, and this runs
	// on the same loop that assigns transcripts.
	deliveries, err := w.stream.ReadNew(ctx, turn.DeadLetterStream, ConsumerGroup,
		w.config.Consumer, w.config.BatchSize, time.Millisecond)
	if err != nil {
		return err
	}
	for _, delivery := range deliveries {
		var refused turn.DeadLetter
		if err := json.Unmarshal(delivery.Event.Payload, &refused); err == nil &&
			refused.FlightID != "" && refused.Ordinal > 0 {
			released, err := w.sequencer.Abandon(ctx, refused.FlightID, refused.Ordinal, w.config.Now())
			if err != nil {
				return err
			}
			w.log.Info("a turn that will never be transcribed stopped holding up the next",
				"flight_id", refused.FlightID, "ordinal", refused.Ordinal, "reason", refused.Reason)
			if err := w.assignAll(ctx, released); err != nil {
				return err
			}
		}
		if err := w.stream.Ack(ctx, turn.DeadLetterStream, ConsumerGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

// sweep unsticks any flight whose head of line has waited long enough. It runs
// on the read loop's own tick because a flight blocked behind a failed turn
// produces no traffic of its own to trigger anything.
func (w *Worker) sweep(ctx context.Context) error {
	now := w.config.Now()
	if now.Sub(w.sweptAt) < w.config.SweepInterval {
		return nil
	}
	w.sweptAt = now
	released, err := w.sequencer.Sweep(ctx, now)
	if err != nil {
		return err
	}
	return w.assignAll(ctx, released)
}

// Process handles one completed transcript. Transient failures stay
// unacknowledged so another worker retries them; a message that can never be
// routed is dead-lettered and acknowledged.
func (w *Worker) Process(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	if envelope.Type != event.TypeTurnCompleted {
		return w.reject(ctx, delivery, fmt.Errorf("event type is %q, want %q", envelope.Type, event.TypeTurnCompleted))
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return w.reject(ctx, delivery, event.UnsupportedSchema("transcript", envelope.SchemaVersion))
	}
	var completed turn.Completed
	if err := json.Unmarshal(envelope.Payload, &completed); err != nil {
		return w.reject(ctx, delivery, fmt.Errorf("decode completed turn: %w", err))
	}
	if err := completed.Validate(); err != nil {
		return w.reject(ctx, delivery, err)
	}

	// Silence is a real outcome and not a transcript. Sequencing it anyway keeps
	// the ordinal run contiguous, so the next turn is not left waiting behind a
	// gap that will never be filled.
	payload := envelope.Payload
	now := w.config.Now()
	released, err := w.sequencer.Offer(ctx, completed.FlightID, completed.Ordinal, payload, now.Add(w.config.GapTolerance), now)
	if err != nil {
		return err
	}
	if err := w.assignAll(ctx, released); err != nil {
		return err
	}
	return w.stream.Ack(ctx, turn.CompletedStream, ConsumerGroup, delivery.EntryID)
}

// assignAll publishes released turns in order and tells the sequencer each one
// is done, which is what releases the turns behind them. A failure leaves the
// rest released and unassigned, and the sequencer hands them out again.
func (w *Worker) assignAll(ctx context.Context, released []Released) error {
	for len(released) > 0 {
		next := released[0]
		released = released[1:]
		if len(next.Skipped) > 0 {
			w.log.Warn("released a turn over a gap that never filled",
				"flight_id", next.FlightID, "ordinal", next.Ordinal, "skipped", next.Skipped)
		}
		if err := w.assign(ctx, next); err != nil {
			return err
		}
		behind, err := w.sequencer.Assigned(ctx, next.FlightID, next.Ordinal, w.config.Now())
		if err != nil {
			return err
		}
		released = append(released, behind...)
	}
	return nil
}

func (w *Worker) assign(ctx context.Context, released Released) error {
	var completed turn.Completed
	if err := json.Unmarshal(released.Payload, &completed); err != nil {
		w.log.Error("released turn is undecodable", "flight_id", released.FlightID, "ordinal", released.Ordinal, "error", err)
		return nil
	}
	if completed.Transcript.NoSpeech || strings.TrimSpace(completed.Transcript.Text) == "" {
		w.log.Debug("turn carried no speech", "flight_id", released.FlightID, "ordinal", released.Ordinal)
		return nil
	}

	// The frequency captured when the pilot keyed up, never whatever is current
	// now. Transcription takes time, and a pilot who has since changed radios
	// still said what they said to the controller they were on.
	channel := completed.Radio.FrequencyHz
	record, _, err := w.flights.Get(ctx, completed.FlightID)
	if err != nil {
		return err
	}
	station, ok, err := w.directory.Calling(ctx, w.handoffs, completed.FlightID, record.AirportID, channel, record.Ownship)
	if err != nil {
		return err
	}
	if !ok {
		// Not an error and not a dead letter. Nobody is working that frequency,
		// which happens constantly: pilots talk on UNICOM, to other pilots, and
		// on channels this facility does not staff.
		w.log.Debug("nobody is staffing the channel the pilot called",
			"flight_id", completed.FlightID, "airport", record.AirportID,
			"frequency_hz", channel, "turn_id", completed.TurnID)
		return nil
	}
	station, pressedKey := w.pressedFor(ctx, completed, station)

	input := contract.Input{
		EventID:    completed.TurnID + ":transcript",
		Kind:       contract.InputPilotTranscript,
		OccurredAt: completed.CompletedAt,
		Flight: contract.FlightView{
			ID:                completed.FlightID,
			Callsign:          record.Callsign,
			ActiveFrequencyHz: channel,
			TurnsCaptured:     record.TurnsCaptured,
			Language:          record.Language,
			Datalink:          record.Can(wire.CapabilityDatalink),
		},
		Station: station,
		World:   w.picture(ctx, record),
		Transcript: &contract.Transcript{
			Text:       completed.Transcript.Text,
			Confidence: completed.Transcript.Confidence,
			TurnID:     completed.TurnID,
			Ordinal:    completed.Ordinal,
			Typed:      completed.Source == turn.SourceTyped,
			Datalink:   completed.Transcript.Datalink,
			Selection:  selection(completed, pressedKey),
		},
	}
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	if err != nil {
		w.log.Error("could not build controller input",
			"flight_id", completed.FlightID, "turn_id", completed.TurnID, "error", err)
		return nil
	}
	// Routing has the turn rather than the envelope it arrived in — the
	// transcript was held back until the pilot's earlier turns were released —
	// but the turn is the correlation, so the chain is unbroken either way.
	envelope.CorrelationID = completed.TurnID
	envelope.CausationID = completed.TurnID + ":stt-completed"
	if _, err := w.stream.Publish(ctx, atcruntime.InputStreamFor(station.Role, envelope.FlightID), envelope); err != nil {
		return err
	}
	w.log.Info("transcript assigned",
		"flight_id", completed.FlightID, "ordinal", released.Ordinal,
		"role", station.Role, "station", station.ID)
	return nil
}

// picture is the shared assembly in internal/surveillance, with routing's own
// logging of the one failure an operator can act on.
func (w *Worker) picture(ctx context.Context, record flight.Record) contract.WorldView {
	view, err := surveillance.Around(ctx, w.world, surveillance.Subject{
		FlightID:   record.ID,
		ObservedAt: record.ObservedAt, Ownship: record.Ownship,
	})
	if err != nil {
		// A missing world picture costs the controller awareness of traffic. It
		// must not cost the pilot their transmission.
		w.log.Warn("no world picture for this transcript",
			"flight_id", record.ID, "facility", record.AirportID, "error", err)
	}
	return view
}

func (w *Worker) reject(ctx context.Context, delivery event.Delivery, cause error) error {
	occurredAt := delivery.Event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = w.config.Now()
	}
	id := delivery.Event.ID
	if strings.TrimSpace(id) == "" {
		id = "entry-" + delivery.EntryID
	}
	dead, err := event.New(id+":routing-dead-letter", event.TypeDeadLetter, occurredAt, atcruntime.DeadLetter{
		EntryID: delivery.EntryID, EventID: delivery.Event.ID,
		EventType: delivery.Event.Type, SchemaVersion: delivery.Event.SchemaVersion,
		Reason: cause.Error(),
	})
	if err != nil {
		return err
	}
	dead.Trace(delivery.Event)
	if _, err := w.stream.Publish(ctx, DeadLetterStream, dead); err != nil {
		return err
	}
	return w.stream.Ack(ctx, turn.CompletedStream, ConsumerGroup, delivery.EntryID)
}
