package transmission

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// Flights answers whether an aircraft is still reachable on a channel.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

// WorkerConfig configures one transmission worker.
type WorkerConfig struct {
	Consumer string
	Roles    []contract.Role
	event.Pace
	// Freshness is how recently the aircraft must have reported the station's
	// frequency for the console to believe it is still listening there.
	Freshness time.Duration
	// Airtime is how long this console holds a station's microphone before the
	// claim lapses. Ignored when no arbiter is configured.
	Airtime time.Duration
	// PauseGrace is how long past Freshness a reply waits in line for a
	// pilot whose telemetry stopped while tuned to the channel, rather than
	// being dropped as not on the frequency.
	PauseGrace time.Duration
	// Sweep is how often the worker asks the arbiter which stations have
	// something waiting that this console did not put in line. Zero is
	// DefaultSweep.
	Sweep time.Duration
	Now   func() time.Time

	// The rest are what only a live console has. Each is off when nil.

	// Arbiter puts every transmission in line for its station's frequency
	// instead of speaking the moment it is decided. Without it the worker
	// sends as outcomes arrive, which is correct for one instance, and two
	// instances working one position can overlap on the air.
	Arbiter Airtime
	// Occupancy marks a channel in use for as long as each transmission on it
	// takes to say, so an AI pilot waiting to call does not key up over the
	// controller (docs/architecture/traffic.md, "The frequency").
	Occupancy frequency.Occupancy
	// Waits records how long each transmission waited for its channel
	// (airtime_ms), which staffing splits a position on (#1103).
	Waits frequency.Waits
	// Hearings holds an AI aircraft's transmissions for the real pilots on the
	// channel to hear (#1135): before the AI aircraft is sent one, every real
	// pilot whose cockpit says when it has played something overheard is
	// recorded as owing it, and the AI cockpit acts on it only once none does.
	Hearings frequency.Hearings
	// Queries lets the worker ask the aircraft. Without it a query is logged
	// and not sent, and the controller that asked hears nothing back in time.
	Queries Queries
	// Voices says every transmission in its station's voice, with the accent
	// of the place Places puts the station in.
	Voices Voices
	Places Places
	// Hosts voices a combined station as its host.
	Hosts Hosts
}

// Worker carries committed controller outcomes to the aircraft they were meant
// for.
//
// It follows every hosted role's outcome stream, which is why it can run on an
// instance holding neither the controller that decided nor the socket that will
// speak. That is the whole point of the seam: deciding, delivering and speaking
// are three jobs that scale separately.
type Worker struct {
	flights     Flights
	generations Generations
	ledger      Ledger
	stream      event.Stream
	airtime     Airtime
	occupancy   frequency.Occupancy
	waits       frequency.Waits
	hearings    frequency.Hearings
	voices      Voices
	places      Places
	hosts       Hosts
	config      WorkerConfig
	log         *slog.Logger

	// stations is every station this worker has queued something for, so a
	// drain that raced a release is picked up on the next lap rather than
	// waiting for the next aircraft to speak. Roles share it because a combined
	// position binds several of them to one station, and that station's
	// frequency is one frequency.
	mu       sync.Mutex
	stations map[string]bool
	// swept is when the arbiter was last asked for stations with
	// transmissions waiting (sweep).
	swept time.Time
	// draining is one lock per station, for this console's own goroutines.
	//
	// The airtime lease keeps two consoles off one frequency, and it lets its
	// holder take it again so one drain can span a long queue. That makes every
	// goroutine of the console holding it a holder too, and this worker runs
	// one per role: three of them read the same front entry inside two
	// milliseconds and a pilot heard "climb and maintain flight level three
	// eight zero" three times. The lease is between consoles; this is within one.
	draining map[string]*sync.Mutex
	// queries remembers what the aircraft was asked, for its answer to find
	// its way back (reading.go).
	queries Queries
}

func NewWorker(flights Flights, generations Generations, ledger Ledger, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if flights == nil || generations == nil || ledger == nil || stream == nil {
		return nil, fmt.Errorf("transmission: flights, generations, ledger and event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("transmission: worker consumer is required")
	}
	if cfg.Airtime <= 0 {
		cfg.Airtime = DefaultAirtime
	}
	if cfg.Sweep <= 0 {
		cfg.Sweep = DefaultSweep
	}
	if len(cfg.Roles) == 0 {
		cfg.Roles = contract.Roles
	}
	for _, role := range cfg.Roles {
		if err := role.Validate(); err != nil {
			return nil, err
		}
	}
	cfg.Pace = cfg.Pace.Or(32)
	if cfg.Freshness <= 0 {
		cfg.Freshness = flight.DefaultFreshness
	}
	if cfg.PauseGrace <= 0 {
		cfg.PauseGrace = DefaultPauseGrace
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{
		flights: flights, generations: generations, ledger: ledger, stream: stream,
		airtime: cfg.Arbiter, occupancy: cfg.Occupancy, waits: cfg.Waits, hearings: cfg.Hearings,
		queries: cfg.Queries, voices: cfg.Voices, places: cfg.Places, hosts: cfg.Hosts,
		config: cfg, log: log,
	}, nil
}

// Run follows every role's outcome stream until the context ends.
func (w *Worker) Run(ctx context.Context) error {
	var loops []func(context.Context) error
	for _, role := range w.config.Roles {
		loops = append(loops, func(ctx context.Context) error { return w.follow(ctx, role) })
	}
	return event.Together(ctx, loops...)
}

// DefaultPauseGrace is PauseGrace unless configured: long enough for a
// stalled client or a short pause, short enough that a pilot who has really
// gone does not hold the channel's line for long.
const DefaultPauseGrace = 30 * time.Second

// slowDrain is how long one drain may hold, or wait for, a station before
// the console says so. Into Cincinnati a handoff decided at 18:00:24 was never
// sent in the ninety seconds the aircraft stayed connected, the transmission
// before it had gone out a second earlier, and the log that would have said why
// went with the container. A drain says what it sends in milliseconds; one
// that holds the frequency for seconds is the thing to look for next time.
const slowDrain = 10 * time.Second

// stationLock is the lock one station is drained under on this console.
func (w *Worker) stationLock(station string) *sync.Mutex {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.draining == nil {
		w.draining = map[string]*sync.Mutex{}
	}
	lock, found := w.draining[station]
	if !found {
		lock = &sync.Mutex{}
		w.draining[station] = lock
	}
	return lock
}

// synthesis is how long a cockpit takes to start saying what it was sent.
const synthesis = time.Second

func (w *Worker) follow(ctx context.Context, role contract.Role) error {
	stream := atcruntime.ControllerOutcomeStream(role)
	return (&event.Subscription{
		Stream: stream, Group: ConsumerGroup,
		Consumer: w.config.Consumer + "-" + string(role), Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(func(ctx context.Context, delivery event.Delivery) error {
		return w.Process(ctx, stream, delivery)
	}), w.drainKnown)
}

// Process handles one committed outcome. Transient failures stay
// unacknowledged so another worker retries; anything that can never be sent is
// acknowledged so the queue is not blocked by it.
func (w *Worker) Process(ctx context.Context, stream string, delivery event.Delivery) error {
	envelope := delivery.Event
	if envelope.Type != event.TypeControllerOutcome {
		return w.discard(ctx, stream, delivery,
			fmt.Errorf("event %s is not a controller outcome", envelope.ID))
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return w.discard(ctx, stream, delivery,
			event.UnsupportedSchema("controller outcome "+envelope.ID, envelope.SchemaVersion))
	}
	var outcome atcruntime.OutcomeEvent
	if err := json.Unmarshal(envelope.Payload, &outcome); err != nil {
		return w.discard(ctx, stream, delivery, fmt.Errorf("decode outcome: %w", err))
	}
	if len(outcome.Outcome.Queries) > 0 {
		if err := w.ask(ctx, envelope, outcome); err != nil {
			return err
		}
	}
	if outcome.Outcome.Transmission == nil {
		// A controller that decided to say nothing is the common case, and
		// nothing here is wrong with it.
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}

	timing := Timing{InputAt: envelope.OccurredAt, ReadAt: w.config.Now()}
	if committed, ok := delivery.WrittenAt(); ok {
		timing.CommittedAt = committed
	}
	station := outcome.Outcome.Transmission.StationID
	if w.airtime == nil || strings.TrimSpace(station) == "" {
		// No arbiter, or a transmission belonging to no published position.
		// There is no frequency to take turns on, so it goes as it always did.
		if err := w.send(ctx, envelope, outcome, timing); err != nil {
			return err
		}
		return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
	}

	waiting := waitingFor(envelope, outcome, envelope.OccurredAt, timing)
	if err := waiting.Validate(); err != nil {
		return w.discard(ctx, stream, delivery, err)
	}
	if err := w.airtime.Wait(ctx, waiting); err != nil {
		return err
	}
	// Acknowledged once it is in line, because from here the queue is where the
	// work lives: it is in Redis, it carries the whole decided envelope, and a
	// console that dies before saying it leaves enough behind for another to
	// finish.
	if err := w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID); err != nil {
		return err
	}
	w.noteStation(station)
	return w.drain(ctx, station)
}

func (w *Worker) noteStation(station string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stations == nil {
		w.stations = map[string]bool{}
	}
	w.stations[station] = true
}

func (w *Worker) knownStations() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	stations := make([]string, 0, len(w.stations))
	for station := range w.stations {
		stations = append(stations, station)
	}
	return stations
}

// drain says everything waiting on one station's frequency, one at a time and
// highest duty first.
//
// A console that does not get the microphone does nothing: whoever holds it is
// working the same queue, and two consoles draining one station is exactly what
// this prevents. The claim is not held across anything slow enough to matter —
// the language model ran long before the outcome was committed.
func (w *Worker) drain(ctx context.Context, station string) error {
	lock := w.stationLock(station)
	asked := time.Now()
	lock.Lock()
	locked := time.Now()
	if waited := locked.Sub(asked); waited > slowDrain {
		w.log.Warn("waited for a frequency another drain was holding",
			"station", station, "waited", waited.Round(time.Millisecond))
	}
	defer func() {
		if holding := time.Since(locked); holding > slowDrain {
			w.log.Warn("held a frequency for a long drain",
				"station", station, "held", holding.Round(time.Millisecond))
		}
		lock.Unlock()
	}()
	held, err := w.airtime.Claim(ctx, station, w.config.Consumer, w.config.Airtime)
	if err != nil || !held {
		return err
	}
	defer func() {
		// Best effort: a microphone this console cannot put down lapses on its
		// own, which is what the lease is for.
		_ = w.airtime.Yield(context.WithoutCancel(ctx), station, w.config.Consumer)
	}()

	for ctx.Err() == nil {
		waiting, found, err := w.airtime.Next(ctx, station, w.config.Consumer)
		if err != nil || !found {
			return err
		}
		var outcome atcruntime.OutcomeEvent
		if err := json.Unmarshal(waiting.Decided.Payload, &outcome); err != nil {
			// It was a valid outcome when it went into the queue, so this is
			// corruption rather than a bad producer. Take it out rather than
			// letting it block the frequency forever.
			w.log.Error("queued transmission could not be decoded",
				"station", station, "id", waiting.ID, "error", err)
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return err
			}
			continue
		}
		if outcome.Outcome.Transmission == nil {
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return err
			}
			continue
		}
		if outcome.Outcome.Transmission.Stale(w.config.Now()) {
			// What it says was true when it was decided. Said now it is a turn
			// from a place the aircraft has left, or traffic that has gone.
			if err := w.stale(ctx, waiting, outcome); err != nil {
				return err
			}
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return err
			}
			continue
		}
		channel := outcome.Outcome.Transmission.FrequencyHz
		if waiting.Duty != DutyImmediate && !outcome.Outcome.Transmission.Datalink &&
			!w.clear(ctx, outcome.FlightID, station, channel, waiting.Duty) {
			// Somebody is on the air, or a cockpit on the channel is still
			// saying what came before: it waits in line, and the next lap
			// looks again (#1138). A safety alert does not wait. An
			// instruction to a real pilot holds the channel while it waits, so
			// nobody the console flies keys up ahead of it (#1211).
			if waiting.Duty == DutyRoutine {
				w.holdNext(ctx, outcome, station, channel)
			}
			return nil
		}
		if waiting, err := w.pausedFor(ctx, outcome); err != nil || waiting {
			// The pilot's telemetry has stopped on this channel: they are
			// paused, not gone. The reply waits in line for them, and the next
			// lap looks again.
			return err
		}
		// A send that fails transiently leaves the entry in line, so the next
		// drain says it rather than the pilot never hearing it.
		if err := w.send(ctx, waiting.Decided, outcome, waiting.Timing); err != nil {
			return err
		}
		if waiting.Duty == DutyRoutine && w.occupancy != nil && channel != 0 {
			// Said: the channel is the controller's now, by its own claim.
			if err := w.occupancy.Release(ctx, channel, frequency.NextUpHolder(station)); err != nil {
				w.log.Debug("next-up hold not released", "frequency_hz", int64(channel), "error", err)
			}
		}
		if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
			return err
		}
	}
	return nil
}

// holdNext keeps channel for an instruction to a real pilot that is waiting for
// it, for NextUpWindow from now, unless the pilot is paused there: a pilot
// whose reports stopped is not worth silencing everybody else for.
func (w *Worker) holdNext(ctx context.Context, outcome atcruntime.OutcomeEvent, station string, channel contract.FrequencyHz) {
	if w.occupancy == nil || channel == 0 {
		return
	}
	if paused, err := w.pausedFor(ctx, outcome); err != nil || paused {
		return
	}
	until := w.config.Now().Add(frequency.NextUpWindow)
	if err := w.occupancy.Occupy(ctx, channel, w.siteOf(ctx, outcome.FlightID, station),
		frequency.NextUpHolder(station), until); err != nil {
		w.log.Debug("channel not held for the instruction waiting", "frequency_hz", int64(channel), "error", err)
	}
}

// drainKnown works every station this worker has queued for.
//
// It runs each lap because a drain can lose a race: one console can put a
// transmission in line in the moment between another checking the queue and
// putting the microphone down. Without this, that transmission would wait for
// the next aircraft to speak on the frequency.
func (w *Worker) drainKnown(ctx context.Context) error {
	if w.airtime == nil {
		return nil
	}
	w.sweep(ctx)
	for _, station := range w.knownStations() {
		if err := w.drain(ctx, station); err != nil {
			return err
		}
	}
	return nil
}

// DefaultSweep is how often a worker looks for stations it did not queue for.
const DefaultSweep = 5 * time.Second

// sweep adds to this worker's stations every station the arbiter says has
// something waiting, every Sweep.
//
// A worker drains only the stations it has queued for, and that list is this
// process's. A transmission is acknowledged once it is in line, so one put in
// line by a console that stopped before saying it — a rollout, or a drain that
// found the channel busy and left it for the next lap — was waiting in Redis
// with no console that knew to look, until something else was queued on that
// station by a console that then drained it. On a quiet frequency that was
// never.
func (w *Worker) sweep(ctx context.Context) {
	lined, ok := w.airtime.(Lined)
	if !ok {
		return
	}
	now := time.Now()
	w.mu.Lock()
	due := now.Sub(w.swept) >= w.config.Sweep
	if due {
		w.swept = now
	}
	w.mu.Unlock()
	if !due {
		return
	}
	stations, err := lined.Lined(ctx)
	if err != nil {
		w.log.Debug("stations with transmissions waiting not read", "error", err)
		return
	}
	for _, station := range stations {
		w.noteStation(station)
	}
}

// pausedFor reports that the aircraft a transmission is for is paused on its
// channel (flight.Record.Paused), so the transmission waits rather than going
// undelivered.
func (w *Worker) pausedFor(ctx context.Context, outcome atcruntime.OutcomeEvent) (bool, error) {
	transmission := outcome.Outcome.Transmission
	if transmission.Datalink {
		return false, nil
	}
	record, found, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil || !found {
		return false, err
	}
	paused := record.Paused(transmission.FrequencyHz, w.config.Freshness, w.config.PauseGrace, w.config.Now())
	if paused {
		w.log.Debug("transmission waiting, aircraft telemetry paused on this frequency",
			"flight_id", outcome.FlightID, "station", transmission.StationID,
			"transmission_id", transmission.ID, "observed_at", record.ObservedAt)
	}
	return paused, nil
}

// send puts one transmission on its way to the aircraft and to everybody else
// on the channel, or reports it undelivered where the pilot is not there to
// hear it. The order of the steps is what each comment says it is for: who
// owes hearing it before anybody is sent it, the ledger before the queue, and
// the voice before the words.
func (w *Worker) send(ctx context.Context, decided event.Envelope, outcome atcruntime.OutcomeEvent, timing Timing) error {
	transmission := *outcome.Outcome.Transmission
	record, found, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil {
		return err
	}
	now := w.config.Now()
	if !found || !record.Addressable(transmission.FrequencyHz, w.config.Freshness, now) {
		// Not a failure of the controller's decision, and not something to
		// retry: the pilot is not there to hear it. Saying so is the point —
		// silently dropping a clearance is how a console comes to believe a
		// pilot was told something they never were.
		w.log.Info("transmission not delivered, aircraft is not on this frequency",
			"flight_id", outcome.FlightID, "role", outcome.Role,
			"station", transmission.StationID, "transmission_id", transmission.ID,
			"connected", record.Connected, "tuned_hz", record.ActiveFrequencyHz,
			"station_hz", transmission.FrequencyHz)
		return w.undelivered(ctx, decided, outcome, transmission, record, reasonNotListening)
	}

	generation, err := w.generations.Next(ctx, outcome.FlightID)
	if err != nil {
		return err
	}
	voice := voiceIn(w.voice(ctx, outcome.Facility, transmission.StationID),
		transmission.SaidIn(), transmission.StationID)
	recordSite := record.Site()
	site := recordSite.For(transmission.StationID)
	listeners, heard := w.expectHearing(ctx, outcome.FlightID, transmission, site, now)
	hearing := "" // what an AI aircraft waits on before it acts
	if flight.Simulated(outcome.FlightID) {
		hearing = heard
	}
	// Said to an aircraft the console flies, with no real pilot on the
	// channel: nobody is listening to the voice, so nothing waits for it.
	unheard := flight.Simulated(outcome.FlightID) && !flight.Audible(listeners, outcome.FlightID, transmission.FrequencyHz, w.config.Freshness, now)
	// A stable envelope ID, so a redelivered outcome cannot queue the same words
	// twice. The generation moves, but the identity of the transmission does not.
	envelope, err := gateway.NewAwaitedEnvelope(
		transmission.ID+":egress", now, outcome.FlightID, record.Epoch, speech(transmission, generation, playable(voice, record)),
		transmission.Elements, hearing, unheard)
	if err != nil {
		w.log.Error("transmission could not be encoded",
			"flight_id", outcome.FlightID, "transmission_id", transmission.ID, "error", err)
		return nil
	}
	envelope.StationID = transmission.StationID
	// The correlation is the turn the pilot spoke, carried here through the
	// transcript and the controller's decision. What goes back on the radio is
	// the last hop of that turn, not a chain of its own.
	envelope.Trace(decided)

	// Recorded before it is queued. An acknowledgement can come back faster than
	// a second write, and an ack with nothing to attribute it to is a delivery
	// the controller never learns about.
	if err := w.ledger.Queued(ctx, Record{
		FlightID: outcome.FlightID, Generation: generation, TransmissionID: transmission.ID,
		Role: outcome.Role, QueuedAt: now, TurnID: envelope.CorrelationID, Timing: timing,
		Readback: transmission.RequiresReadback && !transmission.Datalink,
		// The facility travels with the acknowledgement. Delivery posts the
		// clearance strip when the aircraft acknowledges it, and a strip must
		// say which airport issued it: without the facility every strip was
		// refused, so Departure never learned the SID and never gave its
		// vector.
		Station: contract.StationView{
			ID: transmission.StationID, Facility: outcome.Facility,
			Role: outcome.Role, FrequencyHz: transmission.FrequencyHz,
		},
	}); err != nil {
		return err
	}
	if _, err := w.stream.Publish(ctx, gateway.EgressStream(outcome.FlightID), envelope); err != nil {
		return err
	}
	if !transmission.Datalink {
		// Datalink is not on the air: nobody else hears it, and it holds
		// the channel for nobody.
		w.partyLine(ctx, decided, transmission, voice, listeners, heard)
	}
	// After the frames, so the words reach a HUD no sooner than the voice.
	// A failure leaves it in line, and the record is written on the retry: a
	// line missing from the pilot's record is worse than one said twice, and
	// the egress envelope's stable ID keeps it from being said twice.
	if err := w.aired(ctx, decided, now); err != nil {
		return err
	}
	if !transmission.Datalink {
		if !unheard {
			w.markInUse(ctx, transmission, site, now)
		}
		// Datalink waits for nobody, so it says nothing about the channel.
		w.noteWait(ctx, transmission, site, timing, now)
	}
	w.log.Info("transmission queued", append([]any{
		"flight_id", outcome.FlightID, "role", outcome.Role, "station", transmission.StationID,
		"generation", generation, "epoch", record.Epoch, "turn_id", envelope.CorrelationID,
		"frequency_hz", int64(transmission.FrequencyHz), "datalink", transmission.Datalink,
	}, timing.hops(now, time.Time{}, 0)...)...)
	return nil
}

// expectHearing finds the other aircraft on the channel and records every real
// pilot who owes hearing a transmission, before anybody is sent it, so an AI
// aircraft cannot look before anybody owes it (#1135). It returns those
// aircraft and the hearing's ID. Datalink is not on the air: nobody else
// hears it.
func (w *Worker) expectHearing(ctx context.Context, flightID string, transmission contract.Transmission,
	site frequency.Site, now time.Time) ([]flight.Record, string) {
	if transmission.Datalink {
		return nil, ""
	}
	listeners := w.othersOn(ctx, flightID, transmission.FrequencyHz, now)
	owed := Owing(listeners)
	if !flight.Simulated(flightID) {
		// A real addressee owes it too, and says so with the speak_ack
		// every cockpit sends for its own: the frequency is not clear
		// while the pilot it was for is still hearing it (#1138).
		owed = append(owed, flightID)
	}
	return listeners, expect(ctx, w.hearings, transmission.ID, transmission.FrequencyHz, site, owed, w.log)
}

// markInUse holds the channel for as long as the cockpit takes to say a
// transmission. The record is a courtesy for the pilots waiting to call; the
// transmission has gone either way.
func (w *Worker) markInUse(ctx context.Context, transmission contract.Transmission, site frequency.Site, now time.Time) {
	if w.occupancy == nil {
		return
	}
	until := now.Add(synthesis + contract.SayingFor(transmission.Said()))
	if err := w.occupancy.Occupy(ctx, transmission.FrequencyHz, site,
		frequency.ControllerHolder(transmission.StationID), until); err != nil {
		w.log.Debug("channel not marked in use", "station", transmission.StationID, "error", err)
	}
}

// noteWait records how long a transmission waited for its channel.
func (w *Worker) noteWait(ctx context.Context, transmission contract.Transmission, site frequency.Site, timing Timing, now time.Time) {
	if w.waits == nil || timing.ReadAt.IsZero() || now.Before(timing.ReadAt) {
		return
	}
	if err := w.waits.Waited(ctx, transmission.FrequencyHz, site, transmission.ID, now, now.Sub(timing.ReadAt)); err != nil {
		w.log.Debug("wait for the channel not recorded", "station", transmission.StationID, "error", err)
	}
}

func (w *Worker) discard(ctx context.Context, stream string, delivery event.Delivery, cause error) error {
	occurredAt := delivery.Event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = w.config.Now()
	}
	id := delivery.Event.ID
	if strings.TrimSpace(id) == "" {
		id = "entry-" + delivery.EntryID
	}
	dead, err := event.New(id+":transmission-dead-letter", event.TypeDeadLetter, occurredAt, atcruntime.DeadLetter{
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
	return w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID)
}
