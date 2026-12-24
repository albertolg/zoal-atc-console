package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// Releaser gives back entries a stopping console will not finish.
//
// A console scaled down or rolled over stops in the middle of decisions, and
// what it held stayed claimed in its name until ClaimIdle had passed: every
// rollout made the pilots it was deciding for wait thirty seconds for their
// answers. Released, they are another console's on its next read. A turn the
// stopping console had already committed is found committed and its outcome
// published again, with the same IDs, not decided twice.
type Releaser interface {
	Release(ctx context.Context, stream, group, consumer string, idle time.Duration, entryIDs ...string) error
}

type WorkerConfig struct {
	Role     contract.Role
	Consumer string
	// RealPilots makes this the worker of the role's stream for flights real
	// people fly (ControllerPilotStream). Without it the worker reads the
	// aircraft the console flies itself. A console runs both for each role.
	RealPilots bool
	event.Pace
	// CommitAttempts is how many times one input is decided before the worker
	// gives up on it for now. A losing compare-and-set means another instance
	// committed a turn for this flight while this one was thinking; the state
	// this turn was decided against no longer exists, so the answer is to
	// decide it again on the state that does.
	CommitAttempts int
	// MaxInFlight is how many inputs one console holds claimed and not yet
	// finished, across every flight it is deciding at once.
	MaxInFlight int
	// Now is when a decision is being taken, for the deadlines a controller
	// sets from it. Injectable so a scenario can hold the clock still.
	Now func() time.Time
	// Plans keeps what each position intends for a flight after every turn,
	// for the dashboard. Optional.
	Plans PlanSink
	// Menus keeps the menu each position last offered a flight, so routing
	// can tell a call two seats on one channel both offered from one only
	// the pressed seat did (routing.SameCall). Optional.
	Menus MenuSink
	// Guidance remembers the guidance last published for each flight and
	// position, so a turn that left it as it was publishes nothing. Optional:
	// without it every turn publishes.
	Guidance GuidanceMarks
	// OrderWait bounds how long an input waits for an earlier one of the same
	// flight that another console holds and never finishes (order.go).
	OrderWait time.Duration
}

// Worker subscribes one role to one Redis consumer group. Multiple console
// instances use different consumer names in the same group to share work.
type Worker struct {
	host    *Host
	stream  EventStream
	config  WorkerConfig
	input   string
	outcome string
	dead    string
	group   string
}

func NewWorker(host *Host, stream EventStream, cfg WorkerConfig) (*Worker, error) {
	if host == nil || stream == nil {
		return nil, fmt.Errorf("atc runtime: worker host and event stream are required")
	}
	if err := cfg.Role.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("atc runtime: worker consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(32)
	if cfg.CommitAttempts <= 0 {
		cfg.CommitAttempts = 3
	}
	if cfg.MaxInFlight <= 0 {
		cfg.MaxInFlight = 64
	}
	if cfg.OrderWait <= 0 {
		cfg.OrderWait = defaultOrderWait
	}
	input := ControllerInputStream(cfg.Role)
	if cfg.RealPilots {
		input = ControllerPilotStream(cfg.Role)
	}
	return &Worker{
		host: host, stream: stream, config: cfg,
		input: input, outcome: ControllerOutcomeStream(cfg.Role),
		dead: ControllerDeadLetterStream(cfg.Role), group: ControllerConsumerGroup(cfg.Role),
	}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	if err := w.stream.EnsureGroup(ctx, w.input, w.group); err != nil {
		return err
	}
	working, stop := context.WithCancel(ctx)
	lanes := w.lanes(working)
	defer func() {
		stop()
		lanes.wait()
		w.release(lanes.unfinished())
	}()
	for {
		if ctx.Err() != nil {
			return nil
		}
		if err := lanes.failed(); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		room := lanes.room(ctx, w.config.ReadBlock)
		if room == 0 {
			continue
		}
		recovered, err := w.stream.ClaimStale(ctx, w.input, w.group, w.config.Consumer, w.config.ClaimIdle, room)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		lanes.dispatch(recovered)

		room = lanes.room(ctx, 0)
		if room == 0 {
			continue
		}
		deliveries, err := w.stream.ReadNew(ctx, w.input, w.group, w.config.Consumer, room, w.config.ReadBlock)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		lanes.dispatch(deliveries)
	}
}

// release hands what this console stopped holding without finishing back to
// the group. Best effort: an entry not released is reclaimed after ClaimIdle,
// as it always was.
func (w *Worker) release(entryIDs []string) {
	releaser, ok := w.stream.(Releaser)
	if !ok || len(entryIDs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := releaser.Release(ctx, w.input, w.group, w.config.Consumer, w.config.ClaimIdle, entryIDs...); err != nil {
		slog.Default().Warn("controller inputs not released on stopping; another console takes them after the claim lapses",
			"role", w.config.Role, "count", len(entryIDs), "error", err)
		return
	}
	slog.Default().Info("controller inputs released on stopping", "role", w.config.Role, "count", len(entryIDs))
}

func (w *Worker) now() time.Time {
	if w.config.Now != nil {
		return w.config.Now()
	}
	return time.Now().UTC()
}

// Process handles one claimed delivery. Transient failures are deliberately
// left unacknowledged; invalid messages are dead-lettered and acknowledged.
func (w *Worker) Process(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	if err := validateControllerInputEnvelope(envelope); err != nil {
		return w.reject(ctx, delivery, err)
	}
	var input contract.Input
	if err := json.Unmarshal(envelope.Payload, &input); err != nil {
		return w.reject(ctx, delivery, fmt.Errorf("decode controller input: %w", err))
	}
	if err := input.Validate(); err != nil {
		return w.reject(ctx, delivery, err)
	}
	if input.EventID != envelope.ID {
		return w.reject(ctx, delivery, fmt.Errorf("input event id %q does not match envelope %q", input.EventID, envelope.ID))
	}
	if input.Station.Role != w.config.Role {
		return w.reject(ctx, delivery, fmt.Errorf("input is assigned to %s, worker hosts %s", input.Station.Role, w.config.Role))
	}
	if envelope.FlightID != "" && envelope.FlightID != input.Flight.ID {
		return w.reject(ctx, delivery, fmt.Errorf("input flight %q does not match envelope %q", input.Flight.ID, envelope.FlightID))
	}

	if flight.Simulated(input.Flight.ID) {
		// Read off the flight and not off the stream, so every model call
		// this decision makes waits behind a real pilot's.
		ctx = contract.ForSimulated(ctx)
	}

	// When the decision is being taken, which is not when the pilot spoke.
	// Every deadline a controller sets is measured from this: transcription,
	// waiting behind an earlier turn and the model's own latency all sit
	// between the two, and a readback window opened at the pilot's clock can
	// already have expired before the clearance is even transmitted.
	//
	// Set here rather than at publication because this is the moment policy
	// runs. A reclaimed input republishes its committed outcome without
	// re-running policy, so this is stamped once per decision rather than once
	// per delivery.
	if input.ReceivedAt.IsZero() {
		input.ReceivedAt = w.now()
	}

	if input.Kind == contract.InputMenuWanted {
		// Nothing was said and nothing is decided: the cockpit tuned this
		// position and wants the calls it can make by button.
		if err := w.publishMenu(ctx, envelope, input); err != nil {
			return err
		}
		// And the lights it cleared, for a cockpit that tuned back or
		// reconnected mid-taxi: sent whether or not they changed, because
		// this cockpit may have none.
		if err := w.publishGuidance(ctx, envelope, input, true); err != nil {
			slog.Default().Warn("controller guidance not published", "role", input.Station.Role,
				"flight_id", input.Flight.ID, "error", err)
		}
		return w.stream.Ack(ctx, w.input, w.group, delivery.EntryID)
	}

	if w.host.Positional(input.Station.Role) && input.Station.ID == "" &&
		input.WorldEvent != nil && input.WorldEvent.Kind == contract.WorldSessionEnded {
		// The pilot pressed "new flight", addressed to the role and not to
		// any position: every position holding a record of the flight hears
		// it, and so does the role-wide record from before the switch.
		return w.everyPosition(ctx, delivery, envelope, input)
	}

	result, decided, err := w.decide(ctx, input)
	if errors.Is(err, ErrOutcomeRefused) {
		w.refusal(input, err)
		return w.reject(ctx, delivery, err)
	}
	if err != nil {
		return err
	}
	if !decided {
		// Beaten to the commit every time. The input is deliberately left
		// unacknowledged rather than dead-lettered: it is a perfectly good turn
		// that kept arriving at a moment somebody else had already changed, and
		// stale reclaim will bring it back when the flight is quieter. It shows
		// as pending work in /metrics, which is exactly what it is.
		return nil
	}
	payload := OutcomeEvent{
		InputEventID: input.EventID, Role: input.Station.Role,
		FlightID: input.Flight.ID, StationID: input.Station.ID,
		Facility:     input.Station.Facility,
		StateVersion: result.StateVersion, Outcome: result.DeliverableOutcome(),
		DecidedAt: result.DecidedAt,
	}
	out, err := event.New(input.EventID+":outcome", event.TypeControllerOutcome, envelope.OccurredAt, payload)
	if err != nil {
		return err
	}
	out.FlightID = input.Flight.ID
	out.StationID = input.Station.ID
	out.Trace(envelope)
	if _, err := w.stream.Publish(ctx, w.outcome, out); err != nil {
		return err
	}
	// After the outcome, so the cockpit is never offered a call about a state
	// whose transmission it has not been sent.
	if err := w.publishMenu(ctx, envelope, input); err != nil {
		slog.Default().Warn("controller menu not published", "role", input.Station.Role,
			"flight_id", input.Flight.ID, "error", err)
	}
	if err := w.publishGuidance(ctx, envelope, input, false); err != nil {
		slog.Default().Warn("controller guidance not published", "role", input.Station.Role,
			"flight_id", input.Flight.ID, "error", err)
	}
	w.keepPlan(ctx, input)
	return w.stream.Ack(ctx, w.input, w.group, delivery.EntryID)
}

// everyPosition decides one input at the role-wide record and at every position
// holding a record of the flight, publishing each position's outcome under an
// event ID of its own.
func (w *Worker) everyPosition(ctx context.Context, delivery event.Delivery, envelope event.Envelope, input contract.Input) error {
	positions, err := w.host.Positions(ctx, input.Flight.ID, input.Station.Role)
	if err != nil {
		return err
	}
	for _, position := range append([]string{""}, positions...) {
		at := input
		at.Station.ID = position
		result, decided, err := w.decide(ctx, at)
		if errors.Is(err, ErrOutcomeRefused) {
			// One position's refusal is not the others': they still forget
			// the flight. This one keeps the state it had.
			w.refusal(at, err)
			continue
		}
		if err != nil {
			return err
		}
		if !decided {
			return nil
		}
		id := input.EventID + ":outcome"
		if position != "" {
			id = input.EventID + "@" + position + ":outcome"
		}
		payload := OutcomeEvent{
			InputEventID: input.EventID, Role: input.Station.Role,
			FlightID: input.Flight.ID, StationID: position,
			Facility:     input.Station.Facility,
			StateVersion: result.StateVersion, Outcome: result.DeliverableOutcome(),
			DecidedAt: result.DecidedAt,
		}
		out, err := event.New(id, event.TypeControllerOutcome, envelope.OccurredAt, payload)
		if err != nil {
			return err
		}
		out.FlightID = input.Flight.ID
		out.StationID = position
		out.Trace(envelope)
		if _, err := w.stream.Publish(ctx, w.outcome, out); err != nil {
			return err
		}
	}
	return w.stream.Ack(ctx, w.input, w.group, delivery.EntryID)
}

// decide runs one input until it commits, or until the worker has tried often
// enough to conclude that this flight is busy and this turn can wait.
//
// A conflict is not a failure. It is two consoles working one aircraft, which
// is the deployment this console is built for, and answering it by tearing down
// the whole role's worker is how one contended turn became an unkillable loop:
// the input was never acknowledged, so it came back, so it conflicted again,
// and every lap of it paid for another language-model call.
func (w *Worker) decide(ctx context.Context, input contract.Input) (Result, bool, error) {
	for attempt := 0; attempt < w.config.CommitAttempts; attempt++ {
		result, err := w.host.Execute(ctx, input)
		if err == nil {
			return result, true, nil
		}
		if !errors.Is(err, ErrStateConflict) {
			return Result{}, false, err
		}
		if ctx.Err() != nil {
			return Result{}, false, nil
		}
	}
	return Result{}, false, nil
}

// refusal logs a decision the runtime would not commit. It is an error in the
// role, and the pilot it was for hears nothing, so it is said loudly.
func (w *Worker) refusal(input contract.Input, err error) {
	slog.Default().Error("controller outcome refused, input dead-lettered", "role", input.Station.Role,
		"station_id", input.Station.ID, "flight_id", input.Flight.ID, "event_id", input.EventID, "error", err)
}

func (w *Worker) reject(ctx context.Context, delivery event.Delivery, cause error) error {
	occurredAt := delivery.Event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	id := delivery.Event.ID
	if strings.TrimSpace(id) == "" {
		id = "entry-" + delivery.EntryID
	}
	payload := DeadLetter{
		EntryID: delivery.EntryID, EventID: delivery.Event.ID,
		EventType: delivery.Event.Type, SchemaVersion: delivery.Event.SchemaVersion,
		Reason: cause.Error(),
	}
	dead, err := event.New(id+":dead-letter", event.TypeDeadLetter, occurredAt, payload)
	if err != nil {
		return err
	}
	dead.Trace(delivery.Event)
	if _, err := w.stream.Publish(ctx, w.dead, dead); err != nil {
		return err
	}
	return w.stream.Ack(ctx, w.input, w.group, delivery.EntryID)
}
