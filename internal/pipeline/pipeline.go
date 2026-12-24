// Package pipeline starts the components that work a pilot's turn, from the
// transcript to the reply, the same way for every console that runs them.
//
// There are two such consoles: cmd/console, which flies aircraft, and the
// replay of a recorded flight, which flies one again to see what this console
// would say now. The replay's whole value is being the same console, and
// written out twice it was not: its controllers were handed fewer ports than
// production's, and each fix that reached one startup had to be remembered for
// the other. So the shape is here once, and what genuinely differs — the
// clock, the consumer name, how fast a quiet stream is read, how a stopped
// component is restarted, and what production layers onto a radio — is
// passed in.
//
// cmd/console stays the composition root. It opens the dataset, the model and
// the aircraft leg, starts this, and then hosts what only a live console has:
// the gateway, the panel, recording, the transcription prompt and the
// operator endpoints.
package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
)

// Config is what differs between the consoles that run one.
type Config struct {
	Shared    *redisstore.Client
	Streams   *redisstore.Streams
	Directory *routing.Directory
	Flights   *flight.Flights
	// Airports files the field the simulator names under the dataset's
	// identifier for it, which a renamed field changes (#1302). Nil records
	// the simulator's own.
	Airports flight.Airports
	// Dependencies are what the seven controllers are handed.
	Dependencies roles.Dependencies
	// Positional are the roles that keep their memory per position rather
	// than per role (docs/architecture/positions.md).
	Positional []contract.Role

	// Consumer names this console in every consumer group. Production names
	// each controller worker after its role as well; ConsumerPerRole says so.
	Consumer        string
	ConsumerPerRole bool
	// Pace is how a quiet stream is read. Zero is each component's own.
	Pace event.Pace
	// ControllerClaimIdle is how long a controller's unacknowledged input waits
	// before another worker takes it. Zero is the runtime's own.
	ControllerClaimIdle time.Duration
	// Now is the clock deadlines and positions are measured on. Nil is the
	// wall clock.
	Now func() time.Time
	// TimerTick is how often due timers are looked for. Zero is activation's
	// own.
	TimerTick time.Duration

	// Radio is the transmission worker's optional ports: what only a live
	// console has, such as airtime arbitration, station voices and the host of
	// a combined seat. The pipeline fills in its consumer, roles, pace, clock
	// and aircraft queries.
	Radio transmission.WorkerConfig

	// Run starts one long-lived component and keeps it running; it must not
	// block. The name is for the operator.
	Run func(name string, component func(context.Context) error)
}

// Pipeline is what a console that started one goes on to need.
type Pipeline struct {
	// Pictures is the fused world picture per area.
	Pictures *redisstore.SurveillancePictureStore
	// Host runs the seven controllers.
	Host *atcruntime.Host
}

// Start starts every component of the pipeline, in the order a turn flows
// through them.
func Start(cfg Config, log *slog.Logger) (*Pipeline, error) {
	if cfg.Shared == nil || cfg.Streams == nil || cfg.Directory == nil || cfg.Flights == nil {
		return nil, fmt.Errorf("pipeline: shared state, streams, a directory and flights are required")
	}
	if cfg.Run == nil {
		return nil, fmt.Errorf("pipeline: a way to run components is required")
	}
	if log == nil {
		log = slog.Default()
	}
	shared, streams := cfg.Shared, cfg.Streams
	consumer, pace := cfg.Consumer, cfg.Pace
	started := func(name string, component func(context.Context) error) {
		log.Info(name+" started", "consumer", consumer)
		cfg.Run(name, component)
	}

	// Who is flying and what they are tuned to.
	projector, err := flight.NewProjector(redisstore.NewFlightStore(shared, 0), streams,
		flight.ProjectorConfig{
			Consumer: consumer, Pace: pace,
			Trails: redisstore.NewTrailStore(shared, 0), Airports: cfg.Airports,
		}, log)
	if err != nil {
		return nil, err
	}
	started("flight projection", projector.Run)

	// The world picture, and the weather each field is reporting.
	pictures := redisstore.NewSurveillancePictureStore(shared, 0)
	fusion, err := surveillance.NewWorker(redisstore.NewSurveillanceReportStore(shared), pictures, streams,
		surveillance.WorkerConfig{Consumer: consumer, Pace: pace, Now: cfg.Now, Rebuild: rebuild(cfg)}, log)
	if err != nil {
		return nil, err
	}
	started("surveillance", fusion.Run)
	sky, err := weather.NewWorker(redisstore.NewWeatherStore(shared, 0), streams,
		weather.WorkerConfig{Consumer: consumer, Pace: pace}, log)
	if err != nil {
		return nil, err
	}
	started("weather", sky.Run)

	// One transcript, one staffed role, in the order the pilot spoke them.
	router, err := routing.NewWorker(cfg.Directory, redisstore.NewSequencerStore(shared),
		cfg.Flights, pictures, streams, routing.WorkerConfig{
			Consumer: consumer, Pace: pace,
			Handoffs: redisstore.NewCustodyStore(shared), Menus: redisstore.NewOfferedMenuStore(shared),
		}, log)
	if err != nil {
		return nil, err
	}
	started("routing", router.Run)

	// The seven controllers, on the production runtime.
	host, err := startControllers(cfg, started)
	if err != nil {
		return nil, err
	}

	// Timers, coordination and world changes, as controller inputs.
	carrier, err := activation.NewWorker(cfg.Flights, cfg.Directory, pictures,
		redisstore.NewControllerTimerStore(shared), redisstore.NewCustodyStore(shared), streams,
		activation.WorkerConfig{Consumer: consumer, Pace: pace, Tick: cfg.TimerTick, Now: cfg.Now}, log)
	if err != nil {
		return nil, err
	}
	started("activation", carrier.Run)

	// What a controller decided, onto the aircraft's radio.
	radioCfg := cfg.Radio
	radioCfg.Consumer, radioCfg.Roles, radioCfg.Pace, radioCfg.Now = consumer, contract.Roles, pace, cfg.Now
	radioCfg.Queries = redisstore.NewAircraftQueryStore(shared)
	radio, err := transmission.NewWorker(cfg.Flights,
		redisstore.NewGenerationStore(shared), redisstore.NewTransmissionLedgerStore(shared, 0), streams,
		radioCfg, log)
	if err != nil {
		return nil, err
	}
	started("transmission", radio.Run)
	started("transmission acknowledgements", radio.FollowAcknowledgements)
	started("aircraft readings", radio.FollowReadings)

	// The record of what was said, which the panel and a replay both read.
	said, err := conversation.NewWorker(redisstore.NewConversationStore(shared, 0), streams,
		conversation.WorkerConfig{Consumer: consumer, Pace: pace, Listeners: cfg.Flights}, log)
	if err != nil {
		return nil, err
	}
	started("conversation", said.Run)

	return &Pipeline{Pictures: pictures, Host: host}, nil
}

// startControllers starts the seven controllers' workers: for each role one
// reading real pilots' flights and one reading the console's own aircraft.
//
// The conversation a controller may be shown is the record this pipeline
// writes, so it is the same in a live console and a replay.
func startControllers(cfg Config, started func(name string, component func(context.Context) error)) (*atcruntime.Host, error) {
	deps := cfg.Dependencies
	if deps.Settings == nil {
		// A replay, or a test, that sets nothing runs with every switch off.
		deps.Settings = contract.FixedSettings{}
	}
	if deps.Exchanges == nil {
		deps.Exchanges = &conversation.Exchanges{Log: redisstore.NewConversationStore(cfg.Shared, 0)}
	}
	registry, err := atcruntime.NewRegistry(roles.Modules(contract.Roles, deps)...)
	if err != nil {
		return nil, err
	}
	host, err := atcruntime.NewHost(registry,
		atcruntime.NewRunner(redisstore.NewControllerStateStore(cfg.Shared), atcruntime.RunnerConfig{
			Positional: cfg.Positional, Telephony: airline.Designators(),
		}))
	if err != nil {
		return nil, err
	}
	for _, role := range host.Roles() {
		name := cfg.Consumer
		if cfg.ConsumerPerRole {
			name = cfg.Consumer + "-" + string(role)
		}
		controllerPace := cfg.Pace
		if cfg.ControllerClaimIdle > 0 {
			controllerPace.ClaimIdle = cfg.ControllerClaimIdle
		}
		// Real pilots and the console's own aircraft are read apart, so
		// however far behind the AI traffic falls no pilot waits for it.
		workers := []struct {
			name       string
			realPilots bool
		}{{string(role) + " controller, real pilots", true}, {string(role) + " controller", false}}
		for _, read := range workers {
			worker, err := atcruntime.NewWorker(host, cfg.Streams, atcruntime.WorkerConfig{
				Role: role, Consumer: name, Pace: controllerPace, Now: cfg.Now,
				RealPilots: read.realPilots,
				Plans:      redisstore.NewPlanStore(cfg.Shared),
				Menus:      redisstore.NewOfferedMenuStore(cfg.Shared),
				Guidance:   redisstore.NewGuidanceMarkStore(cfg.Shared),
			})
			if err != nil {
				return nil, err
			}
			started(read.name, worker.Run)
		}
	}
	return host, nil
}

// rebuild is how often surveillance assembles an area's picture. A replay
// runs on a clock of its own, faster than the wall clock that times the
// shared claim, so it assembles one on every report; a live console at most
// once a second (surveillance.DefaultRebuild).
func rebuild(cfg Config) time.Duration {
	if cfg.Now != nil {
		return -1
	}
	return 0
}
