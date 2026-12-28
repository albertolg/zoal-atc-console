package transmission

import (
	"context"
	"encoding/json"
	"errors"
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
	// (airtime_ms), which staffing splits a position on.
	Waits frequency.Waits
	// Hearings holds an AI aircraft's transmissions for the real pilots on the
	// channel to hear: before the AI aircraft is sent one, every real pilot
	// whose cockpit says when it has played something overheard is recorded as
	// owing it, and the AI cockpit acts on it only once none does.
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
// It follows every hosted role's outcome stream, so it can run on an instance
// holding neither the controller that decided nor the socket that will speak.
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

	// stations is where something may be waiting to be said. Roles share it
	// because a combined position binds several of them to one station, and that
	// station's frequency is one frequency.
	stations stations
	// recent is the list of flights the stations waiting for a channel share.
	recent recentFlights
	// draining is one lock per station, for this console's own goroutines.
	//
	// The airtime lease keeps two consoles off one frequency, and its holder
	// may take it again so one drain can span a long queue. That makes every
	// goroutine of the console holding it a holder too. Without this lock two
	// could read the same front entry and say it twice.
	mu       sync.Mutex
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
	// Nearly every outcome says nothing and is only acknowledged, so many are
	// taken at once.
	cfg.Pace = cfg.Pace.Or(256)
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

// Run follows every role's outcome stream, and says what they put in line, until
// the context ends. The two are apart so that a role with nothing to say, or a
// station waiting for its channel, holds up no other role's reading. It returns
// once every loop has.
func (w *Worker) Run(ctx context.Context) error {
	working, stop := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	var loops []func(context.Context) error
	run := func(loop func(context.Context) error) {
		running.Add(1)
		loops = append(loops, func(ctx context.Context) error {
			defer running.Done()
			return loop(ctx)
		})
	}
	for _, role := range w.config.Roles {
		run(func(ctx context.Context) error { return w.follow(ctx, role) })
	}
	if w.airtime != nil {
		run(w.speak)
	}
	return event.Together(working, loops...)
}

// DefaultPauseGrace is PauseGrace unless configured: long enough for a
// stalled client or a short pause, short enough that a pilot who has really
// gone does not hold the channel's line for long.
const DefaultPauseGrace = 30 * time.Second

// slowDrain is how long one drain may hold a station before the console logs a
// warning. A drain normally sends in milliseconds, so one that
// takes seconds points at whatever is keeping transmissions from going out.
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
	var late event.Late
	return (&event.Subscription{
		Stream: stream, Group: ConsumerGroup,
		Consumer: w.config.Consumer + "-" + string(role), Pace: w.config.Pace, Log: w.log,
	}).Follow(ctx, w.stream, func(ctx context.Context, deliveries []event.Delivery) error {
		err := w.takeAll(ctx, stream, deliveries)
		if err == nil {
			now := time.Now()
			late.Finished(deliveries, now)
			late.Say(now, w.log, "transmissions are late: controllers' outcomes waited to be read", "role", role)
		}
		return err
	})
}

// takeAll handles committed outcomes in order. Those that say nothing are
// acknowledged together; one that does anything is acknowledged as soon as it
// is done.
func (w *Worker) takeAll(ctx context.Context, stream string, deliveries []event.Delivery) error {
	var done []string
	acknowledge := func() error {
		if len(done) == 0 {
			return nil
		}
		entries := done
		done = nil
		return w.stream.Ack(ctx, stream, ConsumerGroup, entries...)
	}
	for _, delivery := range deliveries {
		station, silent, err := w.take(ctx, delivery)
		if err != nil {
			return errors.Join(err, acknowledge())
		}
		done = append(done, delivery.EntryID)
		if silent {
			continue
		}
		if err := acknowledge(); err != nil {
			return err
		}
		if station != "" {
			w.stations.add(station)
		}
	}
	return acknowledge()
}

// Process handles one committed outcome, and says what is waiting on its
// station.
func (w *Worker) Process(ctx context.Context, stream string, delivery event.Delivery) error {
	station, _, err := w.take(ctx, delivery)
	if err != nil {
		return err
	}
	if err := w.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID); err != nil {
		return err
	}
	if station == "" {
		return nil
	}
	_, err = w.drain(ctx, station)
	return err
}

// take does what one committed outcome asks for, short of saying it: the
// station it put a transmission in line for, if it did, and whether there was
// nothing to do. Transient failures are returned, so the entry stays
// unacknowledged and another worker retries; anything that can never be sent is
// set aside so the queue is not blocked by it.
//
// The entry may be acknowledged once this returns: the line is in Redis and
// carries the whole decided envelope, so if this console dies before saying it
// another can finish.
func (w *Worker) take(ctx context.Context, delivery event.Delivery) (station string, silent bool, err error) {
	envelope := delivery.Event
	if envelope.Type != event.TypeControllerOutcome {
		return "", false, w.discard(ctx, delivery,
			fmt.Errorf("event %s is not a controller outcome", envelope.ID))
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return "", false, w.discard(ctx, delivery,
			event.UnsupportedSchema("controller outcome "+envelope.ID, envelope.SchemaVersion))
	}
	var outcome atcruntime.OutcomeEvent
	if err := json.Unmarshal(envelope.Payload, &outcome); err != nil {
		return "", false, w.discard(ctx, delivery, fmt.Errorf("decode outcome: %w", err))
	}
	asked := len(outcome.Outcome.Queries) > 0
	if asked {
		if err := w.ask(ctx, envelope, outcome); err != nil {
			return "", false, err
		}
	}
	if outcome.Outcome.Transmission == nil {
		// Most outcomes say nothing.
		return "", !asked, nil
	}

	timing := Timing{InputAt: envelope.OccurredAt, ReadAt: w.config.Now()}
	if committed, ok := delivery.WrittenAt(); ok {
		timing.CommittedAt = committed
	}
	station = outcome.Outcome.Transmission.StationID
	if w.airtime == nil || strings.TrimSpace(station) == "" {
		// No arbiter, or a transmission belonging to no published position:
		// there is no frequency to take turns on, so it is sent at once.
		_, err := w.send(ctx, Waiting{Decided: envelope, Timing: timing}, outcome)
		return "", false, err
	}
	waiting := waitingFor(envelope, outcome, envelope.OccurredAt, timing)
	if err := waiting.Validate(); err != nil {
		return "", false, w.discard(ctx, delivery, err)
	}
	return station, false, w.airtime.Wait(ctx, waiting)
}

// drain says everything waiting on one station's frequency, one at a time and
// highest duty first, and reports whether something may still be waiting.
//
// A console that does not get the microphone does nothing: whoever holds it is
// working the same queue. The language model ran before the outcome was
// committed, so the claim is not held across anything slow.
func (w *Worker) drain(ctx context.Context, station string) (more bool, err error) {
	lock := w.stationLock(station)
	lock.Lock()
	locked := time.Now()
	defer func() {
		if holding := time.Since(locked); holding > slowDrain {
			w.log.Warn("held a frequency for a long drain",
				"station", station, "held", holding.Round(time.Millisecond))
		}
		lock.Unlock()
	}()
	held, err := w.airtime.Claim(ctx, station, w.config.Consumer, w.config.Airtime)
	if err != nil || !held {
		return true, err
	}
	defer func() {
		// Best effort: a microphone this console cannot put down lapses on its
		// own, which is what the lease is for.
		_ = w.airtime.Yield(context.WithoutCancel(ctx), station, w.config.Consumer)
	}()

	if err := w.dropLateSeparations(ctx, station); err != nil {
		return true, err
	}
	for ctx.Err() == nil {
		waiting, found, err := w.airtime.Next(ctx, station, w.config.Consumer)
		if err != nil || !found {
			return err != nil, err
		}
		if waiting.Settled != nil {
			if err := w.finish(ctx, waiting); err != nil {
				return true, err
			}
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return true, err
			}
			continue
		}
		var outcome atcruntime.OutcomeEvent
		if err := json.Unmarshal(waiting.Decided.Payload, &outcome); err != nil {
			// It was a valid outcome when it went into the queue, so this is
			// corruption. Take it out rather than letting it block the
			// frequency.
			w.log.Error("queued transmission could not be decoded",
				"station", station, "id", waiting.ID, "error", err)
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return true, err
			}
			continue
		}
		if outcome.Outcome.Transmission == nil {
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return true, err
			}
			continue
		}
		if outcome.Outcome.Transmission.Stale(w.config.Now()) {
			// What it says was true when it was decided and is not now, such as
			// a turn from a place the aircraft has left.
			if settled, err := w.stale(ctx, waiting, outcome); err != nil || !settled {
				return true, err
			}
			if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
				return true, err
			}
			continue
		}
		channel := outcome.Outcome.Transmission.FrequencyHz
		if waiting.Duty != DutyImmediate && !outcome.Outcome.Transmission.Datalink &&
			!w.clear(ctx, outcome.FlightID, station, channel, waiting.Duty) {
			// Somebody is on the air, or a cockpit on the channel is still
			// saying what came before: it waits in line, and the next lap looks
			// again. A safety alert does not wait. An instruction to a real
			// pilot, or for separation, holds the channel while it waits, so no
			// aircraft the console flies keys up ahead of it.
			if waiting.Duty.ahead() {
				w.holdNext(ctx, outcome, station, channel)
			}
			return true, nil
		}
		if waiting, err := w.pausedFor(ctx, outcome); err != nil || waiting {
			// The pilot's telemetry has stopped on this channel: they are
			// paused, not gone. The reply waits in line for them, and the next
			// lap looks again.
			return true, err
		}
		if err := w.dropOverruled(ctx, station, waiting, outcome); err != nil {
			return true, err
		}
		// A send that fails transiently leaves the entry in line, so the next
		// drain says it rather than the pilot never hearing it.
		if settled, err := w.send(ctx, waiting, outcome); err != nil || !settled {
			return true, err
		}
		if waiting.Duty.ahead() && w.occupancy != nil && channel != 0 {
			// Said: the channel is the controller's now, by its own claim.
			if err := w.occupancy.Release(ctx, channel, frequency.NextUpHolder(station)); err != nil {
				w.log.Debug("next-up hold not released", "frequency_hz", int64(channel), "error", err)
			}
		}
		if err := w.airtime.Spoken(ctx, station, w.config.Consumer, waiting.ID); err != nil {
			return true, err
		}
	}
	return true, nil
}

// dropLateSeparations sends back every instruction for separation that is out of
// date, wherever it is in line: its aircraft is not kept apart from anything until
// its role has decided again.
func (w *Worker) dropLateSeparations(ctx context.Context, station string) error {
	inLine, err := w.airtime.Separations(ctx, station, w.config.Consumer)
	if err != nil {
		return err
	}
	for _, waiting := range inLine {
		var outcome atcruntime.OutcomeEvent
		if err := json.Unmarshal(waiting.Decided.Payload, &outcome); err != nil || outcome.Outcome.Transmission == nil {
			continue // drain takes it out when it is reached
		}
		if !outcome.Outcome.Transmission.Stale(w.config.Now()) {
			continue
		}
		if settled, err := w.stale(ctx, waiting, outcome); err != nil {
			return err
		} else if !settled {
			continue // said already, or no longer this console's: Next knows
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
// hear it. The order of the steps matters: who owes hearing it before anybody
// is sent it, the ledger before the queue, and the voice before the words.
//
// It is false where the transmission turns out to be settled, or another
// console's to settle: this one has then said nothing (Airtime.Settle).
func (w *Worker) send(ctx context.Context, waiting Waiting, outcome atcruntime.OutcomeEvent) (bool, error) {
	decided, timing := waiting.Decided, waiting.Timing
	transmission := *outcome.Outcome.Transmission
	record, found, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil {
		return false, err
	}
	now := w.config.Now()
	if !found || !record.Addressable(transmission.FrequencyHz, w.config.Freshness, now) {
		// Not a failure of the controller's decision, and not something to
		// retry: the pilot is not there to hear it. The controller is told, so
		// it does not believe the pilot was given a clearance they never heard.
		w.log.Info("transmission not delivered, aircraft is not on this frequency",
			"flight_id", outcome.FlightID, "role", outcome.Role,
			"station", transmission.StationID, "transmission_id", transmission.ID,
			"connected", record.Connected, "tuned_hz", record.ActiveFrequencyHz,
			"station_hz", transmission.FrequencyHz)
		return w.undelivered(ctx, waiting, outcome, record, reasonNotListening)
	}

	generation, err := w.generations.Next(ctx, outcome.FlightID)
	if err != nil {
		return false, err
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
		return true, nil
	}
	envelope.StationID = transmission.StationID
	// The correlation is the turn the pilot spoke, carried through the
	// transcript and the controller's decision, so the reply is the last hop of
	// that turn.
	envelope.Trace(decided)

	// Recorded before it is queued. An acknowledgement can come back faster than
	// a second write, and an ack with nothing to attribute it to is a delivery
	// the controller never learns about.
	if err := w.ledger.Queued(ctx, Record{
		FlightID: outcome.FlightID, Generation: generation, TransmissionID: transmission.ID,
		Role: outcome.Role, QueuedAt: now, TurnID: envelope.CorrelationID, Timing: timing,
		Readback: transmission.RequiresReadback && !transmission.Datalink,
		// The facility travels with the acknowledgement: Delivery posts the
		// clearance strip when the aircraft acknowledges it, and a strip that
		// does not say which airport issued it is refused.
		Station: contract.StationView{
			ID: transmission.StationID, Facility: outcome.Facility,
			Role: outcome.Role, FrequencyHz: transmission.FrequencyHz,
		},
	}); err != nil {
		return false, err
	}
	if settled, err := w.settle(ctx, waiting, FateSaid, gateway.EgressStream(outcome.FlightID), envelope); err != nil || !settled {
		return false, err
	}
	if !transmission.Datalink {
		// Datalink is not on the air: nobody else hears it, it holds the
		// channel for nobody, and it waited for nobody.
		w.partyLine(ctx, decided, transmission, voice, listeners, heard)
		if !unheard {
			w.markInUse(ctx, transmission, site, now)
		}
		w.noteWait(ctx, transmission, site, timing, now)
	}
	// After the frames, so the words reach a HUD no sooner than the voice, and
	// last, because a failure leaves it in line for drain to do only this again.
	if err := w.aired(ctx, decided, now); err != nil {
		return true, err
	}
	w.log.Info("transmission queued", append([]any{
		"flight_id", outcome.FlightID, "role", outcome.Role, "station", transmission.StationID,
		"generation", generation, "epoch", record.Epoch, "turn_id", envelope.CorrelationID,
		"frequency_hz", int64(transmission.FrequencyHz), "datalink", transmission.Datalink,
	}, timing.hops(now, time.Time{}, 0)...)...)
	return true, nil
}

// settle records what becomes of a transmission and publishes it. It is false
// where that has been settled or is no longer this console's to do. One that was
// never in line has nobody to race, and is only published.
func (w *Worker) settle(ctx context.Context, waiting Waiting, fate Fate, stream string, envelope event.Envelope) (bool, error) {
	if waiting.ID == "" {
		_, err := w.stream.Publish(ctx, stream, envelope)
		return err == nil, err
	}
	settled, ours, err := w.airtime.Settle(ctx, waiting.Station, w.config.Consumer, waiting.ID,
		Settlement{Fate: fate, Stream: stream, Envelope: envelope})
	if err != nil || !ours {
		return false, err
	}
	_, err = w.airtime.Publish(ctx, settled)
	return err == nil, err
}

// finish does what is left of a transmission a console settled and then stopped,
// or failed, before it had taken it out of the line. What was settled is
// published as it was recorded, and nothing is decided again: not even where
// the words have gone out of date since, because the pilot may have them.
func (w *Worker) finish(ctx context.Context, waiting Waiting) error {
	published, err := w.airtime.Publish(ctx, *waiting.Settled)
	if err != nil || waiting.Settled.Fate != FateSaid {
		return err
	}
	now := w.config.Now()
	if outcome, ok := event.Read[atcruntime.OutcomeEvent](waiting.Decided, waiting.Decided.Type); published && ok &&
		outcome.Outcome.Transmission != nil && !outcome.Outcome.Transmission.Datalink {
		// Sent only now, so nobody else on the channel has heard it either.
		said, site, hearing := *outcome.Outcome.Transmission, w.siteOf(ctx, outcome.FlightID, waiting.Station), ""
		if w.hearings != nil {
			hearing = said.ID
		}
		w.partyLine(ctx, waiting.Decided, said, voiceIn(w.voice(ctx, outcome.Facility, said.StationID), said.SaidIn(), said.StationID),
			w.othersOn(ctx, outcome.FlightID, said.FrequencyHz, now), hearing)
		w.markInUse(ctx, said, site, now)
		w.noteWait(ctx, said, site, waiting.Timing, now)
	}
	return w.aired(ctx, waiting.Decided, now)
}

// expectHearing finds the other aircraft on the channel and records every real
// pilot who owes hearing a transmission, before anybody is sent it, so an AI
// aircraft cannot look before anybody owes it. It returns those aircraft and
// the hearing's ID. Datalink is not on the air: nobody else hears it.
func (w *Worker) expectHearing(ctx context.Context, flightID string, transmission contract.Transmission,
	site frequency.Site, now time.Time) ([]flight.Record, string) {
	if transmission.Datalink {
		return nil, ""
	}
	listeners := w.othersOn(ctx, flightID, transmission.FrequencyHz, now)
	owed := Owing(listeners)
	if !flight.Simulated(flightID) {
		// A real addressee owes it too, and answers with the speak_ack every
		// cockpit sends for its own: the frequency is not clear while the pilot
		// it was for is still hearing it.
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

// discard sets aside an outcome that can never be said, with the reason.
func (w *Worker) discard(ctx context.Context, delivery event.Delivery, cause error) error {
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
	_, err = w.stream.Publish(ctx, DeadLetterStream, dead)
	return err
}
