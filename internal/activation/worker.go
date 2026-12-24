package activation

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// WorkerConfig configures one activation worker.
type WorkerConfig struct {
	Consumer string
	Roles    []contract.Role
	event.Pace
	// Tick is how often due timers are looked for. A controller's deadlines are
	// tens of seconds, so this only has to be small next to those.
	Tick time.Duration
	// WorldInterval is how often an aircraft's own movement is put in front of
	// the controllers watching it. Every telemetry frame would be five a second
	// on the surface, which is a controller turn per frame for a picture that
	// has barely changed.
	WorldInterval time.Duration
	Now           func() time.Time
}

// Worker carries everything a controller decided that is not a transmission.
//
// It follows committed outcomes for the timers and coordination in them, fires
// the timers when they come due, and turns position reports into the world
// changes a controller watches. All three produce the same thing: one
// contract.Input on the target role's stream, with an event ID stable enough
// that firing twice is deduplicated rather than doubled.
type Worker struct {
	facts    facts
	timers   Timers
	interest Interest
	stream   event.Stream
	config   WorkerConfig
	log      *slog.Logger

	mu       sync.Mutex
	reported map[string]int64
}

func NewWorker(flights Flights, stations Stations, pictures surveillance.PictureSource, timers Timers, interest Interest,
	stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if flights == nil || stations == nil || timers == nil || interest == nil || stream == nil {
		return nil, fmt.Errorf("activation: flights, stations, timers, interest and the event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("activation: worker consumer is required")
	}
	if len(cfg.Roles) == 0 {
		cfg.Roles = contract.Roles
	}
	cfg.Pace = cfg.Pace.Or(32)
	if cfg.Tick <= 0 {
		cfg.Tick = time.Second
	}
	if cfg.WorldInterval <= 0 {
		cfg.WorldInterval = 2 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{
		facts:  facts{flights: flights, station: stations, world: pictures, interest: interest},
		timers: timers, interest: interest, stream: stream, config: cfg, log: log,
		reported: map[string]int64{},
	}, nil
}

// Run follows every role's outcomes, the clock, and the aircraft, until the
// context ends.
func (w *Worker) Run(ctx context.Context) error {
	loops := []func(context.Context) error{w.fireTimers, w.followTelemetry, w.followSessions, w.followRunwayChanges}
	for _, role := range w.config.Roles {
		loops = append(loops, func(ctx context.Context) error { return w.followOutcomes(ctx, role) })
	}
	return event.Together(ctx, loops...)
}

func (w *Worker) publish(ctx context.Context, input contract.Input, parent event.Envelope) error {
	envelope, err := atcruntime.NewControllerInputEnvelope(input)
	if err != nil {
		w.log.Error("could not build controller input",
			"role", input.Station.Role, "flight_id", input.Flight.ID, "error", err)
		return nil
	}
	if strings.TrimSpace(parent.ID) != "" {
		envelope.Trace(parent)
	} else {
		// A deadline passing is caused by no message at all. The wake-up is
		// the start of its own chain rather than a hop in somebody else's.
		envelope.CorrelationID = envelope.ID
	}
	_, err = w.stream.Publish(ctx, atcruntime.InputStreamFor(input.Station.Role, envelope.FlightID), envelope)
	return err
}
