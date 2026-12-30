package flightreplay

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/llm"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	"github.com/x-z7a/zoal-atc-console/internal/pipeline"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/terrain"
)

// Config is what a replay needs that is not in the capture.
type Config struct {
	// Redis and Prefix are the shared state. The prefix should be its own, so a
	// replay never reads or writes a facility somebody is flying.
	Redis  string
	Prefix string
	// XPlane is the installation the dataset is built from. The capture holds
	// no navdata: a flight is a journey through published data rather than a
	// copy of it, and replaying it against a newer cycle is a thing worth being
	// able to do.
	XPlane string
	// LLM is the provider the controllers judge with. The real one: what this
	// exists to exercise is whether the prompts can read what the transcriber
	// actually produced.
	LLM llm.BackendConfig
	// Started is where the simulated clock begins, which is the first moment in
	// the capture.
	Started time.Time
	// Positional are the roles that keep memory per position
	// (docs/architecture/positions.md). cmd/console switches every role.
	Positional []contract.Role
}

// Console is every component `cmd/console` assembles except the aircraft leg.
//
// There is no gateway and no transcription. The capture holds `stt.completed`
// envelopes, so the replay publishes those and everything downstream of them —
// routing, seven controllers, coordination, timers, delivery and the record —
// is the production path, on real Redis, every hop a consumer group.
type Console struct {
	shared  *redisstore.Client
	streams *redisstore.Streams
	record  *redisstore.ConversationStore
	// ownership is the flight lease. There is no gateway in a replay and
	// connectedness is read from the lease rather than stored, so the replay
	// holds it itself or the aeroplane is one nobody is working.
	ownership *redisstore.OwnershipStore
	dataset   *navdata.Dataset
	clock     *clock
	log       *slog.Logger
	// pilots are the aircraft being replayed, by flight: what each one filed,
	// where its radio is tuned, and what it has heard. One for a replay of a
	// flight; several for a convoy of copies flying one route.
	pilotsMutex sync.Mutex
	pilots      map[string]*pilot

	mutex   sync.Mutex
	stopped []workerFailure
}

// workerFailure is a component that stopped before the replay did, whether or
// not it was restarted. Any of them means the transcript is about a console
// that was not whole.
type workerFailure struct {
	Worker string
	Err    error
}

// Stopped is every worker that ended early.
func (c *Console) Stopped() []workerFailure {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	return append([]workerFailure(nil), c.stopped...)
}

func (f *workerFailure) String() string {
	if f.Err == nil {
		return f.Worker + " returned"
	}
	return f.Worker + ": " + f.Err.Error()
}

// Start builds the dataset, opens Redis and runs every worker.
// Start builds the replay console. log is where the components talk,
// discarded when nil, because a replay prints a transcript and a whole flight
// of worker logs would bury it.
func Start(ctx context.Context, cfg Config, log *slog.Logger) (*Console, error) {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if cfg.XPlane == "" {
		return nil, fmt.Errorf("flightreplay: an X-Plane installation is required to build the dataset")
	}
	shared, err := redisstore.Open(ctx, redisstore.Config{Addr: cfg.Redis, Prefix: cfg.Prefix})
	if err != nil {
		return nil, err
	}

	// The dataset first, because nothing that reads it can start without it.
	datasets := redisstore.NewNavdataStore(shared, 0, 0)
	builder, err := navdata.NewBuilder(datasets, "replay", log)
	if err != nil {
		return nil, err
	}
	if _, err := builder.Ensure(ctx, cfg.XPlane); err != nil {
		return nil, err
	}
	dataset, err := navdata.Open(ctx, datasets)
	if err != nil {
		return nil, err
	}

	streams := redisstore.NewStreams(shared)
	flightStore := redisstore.NewFlightStore(shared, 0)
	ownership, err := redisstore.NewOwnershipStore(shared, "replay", 0)
	if err != nil {
		return nil, err
	}
	// The strip outranks the simulator, as it does in cmd/console: the callsign
	// comes from the filed plan before the aircraft reports one. Without it a
	// replay spoke to a nameless aircraft for its first minute that the real
	// console had been calling AC21.
	var console *Console
	flights := flight.New(flightStore, ownership, flight.FlightsConfig{Filed: filedCallsigns(func(flightID string) *contract.FlightPlan {
		if console == nil {
			return nil
		}
		return console.planOf(flightID)
	})})
	weatherStore := redisstore.NewWeatherStore(shared, 0)
	record := redisstore.NewConversationStore(shared, 0)

	console = &Console{
		shared: shared, streams: streams, record: record, ownership: ownership,
		dataset: dataset, clock: newClock(cfg.Started), log: log,
	}

	// The provider the controllers judge with, warmed before anything is
	// published so the first transcript does not pay for a cold model.
	ready, cancel := context.WithTimeout(ctx, time.Minute)
	provider, err := llm.Open(ready, cfg.LLM)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("flightreplay: the controllers need their model: %w", err)
	}
	language, err := llm.NewService(provider, redisstore.NewModelCompletionStore(shared, 0), streams,
		llm.ServiceConfig{Timeout: 3 * time.Minute, Concurrent: 4}, log)
	if err != nil {
		return nil, err
	}

	directory, err := routing.NewDirectory(dataset, routing.DirectoryConfig{
		Filed: redisstore.NewFlightPlanStore(shared, 0),
	})
	if err != nil {
		return nil, err
	}
	sectors, err := routing.NewDirectory(dataset, routing.DirectoryConfig{
		SectorModel: language,
		Staffing:    redisstore.NewStaffingStore(shared), Load: redisstore.NewOccupancyStore(shared),
		Handoffs: redisstore.NewCustodyStore(shared),
	})
	if err != nil {
		return nil, err
	}

	// A worker that stops is recorded rather than logged and forgotten.
	//
	// The logs are discarded by default so the transcript is readable, and that
	// hid a real failure: the transmission worker returned immediately, nothing
	// consumed the outcome streams, and the replay produced a transcript full
	// of lines no aircraft was ever sent. A silent console that looks healthy is
	// the exact failure this project keeps finding in production, and a harness
	// is not allowed to have it either.
	//
	// A worker that fails is restarted, as cmd/console's supervisor restarts
	// it, because that is the console being replayed. Leaving it dead made one
	// transient Center error stall every later turn for the whole of its settle
	// window, and a forty-seven turn flight ran into the test's timeout before
	// the failure was ever printed. One that returns without an error has
	// finished, which nothing here should, so it is recorded and left.
	run := func(name string, fn func(context.Context) error) {
		go func() {
			for {
				err := fn(ctx)
				if ctx.Err() != nil {
					return
				}
				log.Error("replay worker stopped", "worker", name, "error", err)
				console.mutex.Lock()
				console.stopped = append(console.stopped, workerFailure{Worker: name, Err: err})
				console.mutex.Unlock()
				if err == nil {
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}()
	}
	const block = 50 * time.Millisecond

	// 	// The filed plan is read off the console rather than passed in, because the
	// dependencies are built before the replay knows which flight it is about to put
	// in. Nothing is fetched: it is whatever the capture carried.
	filed := contract.FlightPlansFunc(func(_ context.Context, flightID string) (contract.FlightPlan, bool, error) {
		plan := console.planOf(flightID)
		if plan == nil {
			return contract.FlightPlan{}, false, nil
		}
		return *plan, true, nil
	})
	// The ground the console works to, kept where the console keeps it, so a
	// replay after a flight reads no tile the flight did not.
	ground, err := terrain.New(dataset, terrain.GroundConfig{
		Scenery: terrain.SceneryUnder(cfg.XPlane), Cache: terrain.DefaultCache(),
	}, log)
	if err != nil {
		return nil, err
	}
	deps, err := controllerDependencies(dataset, directory, sectors, weatherStore, shared, language, filed, ground, console.clock)
	if err != nil {
		return nil, err
	}

	// Everything a turn crosses, started the way cmd/console starts it, on the
	// replay's own clock.
	//
	// The clock matters for three of them. Surveillance fuses on it, or every
	// report is hours old by the wall clock and coasts out the moment it is
	// fused: the first convoy called no traffic at all, with two of its own
	// aircraft at the same level a mile apart. The controllers arm their
	// timers from it and activation fires them by it; on two different clocks
	// a deadline set at 16:54 wall time never came due in a flight replayed at
	// 14:52, and not one stand-by was ever answered.
	if _, err := pipeline.Start(pipeline.Config{
		Shared: shared, Streams: streams, Directory: directory, Flights: flights, Airports: dataset,
		Dependencies: deps, Positional: cfg.Positional,
		Consumer: "replay", Pace: event.Pace{ReadBlock: block},
		ControllerClaimIdle: time.Minute, TimerTick: 100 * time.Millisecond,
		Now: console.clock.Now,
		Run: run,
	}, log); err != nil {
		return nil, err
	}

	return console, nil
}

// Publish puts one captured envelope back on the stream it came off.
func (c *Console) Publish(ctx context.Context, stream string, envelope event.Envelope) error {
	_, err := c.streams.Publish(ctx, stream, envelope)
	return err
}

// Said is the record of the flight as it has just been flown: what the pilot
// said, what each position answered, and whether the aeroplane got it.
func (c *Console) Said(ctx context.Context, flightID string) ([]conversation.Entry, error) {
	return c.record.Read(ctx, flightID, 0)
}

// Close releases the shared connection. The workers stop with the context.
func (c *Console) Close() error { return c.shared.Close() }

// filedCallsigns is the callsigns on the plans the capture carried.
func filedCallsigns(planOf func(flightID string) *contract.FlightPlan) flight.Filed {
	return flight.FiledFunc(func(_ context.Context, flightID string) (string, bool, error) {
		plan := planOf(flightID)
		if plan == nil || plan.Callsign == "" {
			return "", false, nil
		}
		return plan.Callsign, true, nil
	})
}

// pilot is one aircraft the replay is flying.
type pilot struct {
	flightID string
	plan     *contract.FlightPlan
	// radio is where this aircraft is actually tuned, which follows the
	// replay's own handoffs rather than the day's.
	radio radio
	// delivered counts what this aircraft acknowledged.
	mutex     sync.Mutex
	delivered int
}

// board puts an aircraft on the replay, with the plan it filed.
func (c *Console) board(flightID string, plan *contract.FlightPlan) *pilot {
	c.pilotsMutex.Lock()
	defer c.pilotsMutex.Unlock()
	if c.pilots == nil {
		c.pilots = map[string]*pilot{}
	}
	boarded := &pilot{flightID: flightID, plan: plan}
	c.pilots[flightID] = boarded
	return boarded
}

// pilotOf is the aircraft flying a flight, or nil for one the replay is not.
func (c *Console) pilotOf(flightID string) *pilot {
	c.pilotsMutex.Lock()
	defer c.pilotsMutex.Unlock()
	return c.pilots[flightID]
}

// planOf is the plan a replayed flight filed.
func (c *Console) planOf(flightID string) *contract.FlightPlan {
	if boarded := c.pilotOf(flightID); boarded != nil {
		return boarded.plan
	}
	return nil
}
