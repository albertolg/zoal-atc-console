package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

const (
	ConsumerGroup = "weather-workers"
	// DeadLetterStream holds reports that can never be read, as distinct from
	// ones that can be retried.
	DeadLetterStream = "weather-dead-letter"
)

// Store is where the canonical observation per station lives.
type Store interface {
	Record(ctx context.Context, observation contract.Observation) (bool, error)
}

// WorkerConfig configures one weather worker.
type WorkerConfig struct {
	Consumer string
	event.Pace
	Now func() time.Time
}

// Worker turns the reports aircraft send into the canonical picture.
//
// Every connected aircraft sends the whole world every ten minutes, so most of
// what arrives here is a repeat of what is already stored. That is not waste to
// suppress: it is what makes the picture survive one pilot disconnecting, and
// the store settles it by observation time rather than by arrival.
type Worker struct {
	store  Store
	stream event.Stream
	config WorkerConfig
	log    *slog.Logger
}

func NewWorker(store Store, stream event.Stream, cfg WorkerConfig, log *slog.Logger) (*Worker, error) {
	if store == nil || stream == nil {
		return nil, fmt.Errorf("weather: observation store and event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("weather: worker consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(8)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Worker{store: store, stream: stream, config: cfg, log: log}, nil
}

func (w *Worker) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.WeatherStream, Group: ConsumerGroup,
		Consumer: w.config.Consumer, Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Process))
}

// Process handles one report. A report that cannot be decoded is dead-lettered
// and acknowledged; a store that is unavailable leaves the message unacked so
// another worker retries it.
func (w *Worker) Process(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	if envelope.Type != event.TypeWeatherReported {
		return w.reject(ctx, delivery, fmt.Errorf("event %s is not a weather report", envelope.ID))
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return w.reject(ctx, delivery,
			event.UnsupportedSchema("weather report "+envelope.ID, envelope.SchemaVersion))
	}
	var report gateway.WeatherReport
	if err := json.Unmarshal(envelope.Payload, &report); err != nil {
		return w.reject(ctx, delivery, fmt.Errorf("decode weather report: %w", err))
	}

	reportedAt := report.ReportedAt
	if reportedAt.IsZero() {
		reportedAt = w.config.Now()
	}
	observations := ParseBundle(report.Text, reportedAt)
	applied := 0
	for _, observation := range observations {
		if observation.ObservedAt.IsZero() {
			continue
		}
		newer, err := w.store.Record(ctx, observation)
		if err != nil {
			return err
		}
		if newer {
			applied++
		}
	}
	w.log.Debug("weather report projected",
		"flight_id", report.Identity.FlightID, "stations", len(observations), "newer", applied)
	return w.stream.Ack(ctx, gateway.WeatherStream, ConsumerGroup, delivery.EntryID)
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
	dead, err := event.New(id+":weather-dead-letter", event.TypeDeadLetter, occurredAt, map[string]string{
		"entry_id": delivery.EntryID, "event_id": delivery.Event.ID, "reason": cause.Error(),
	})
	if err != nil {
		return err
	}
	dead.Trace(delivery.Event)
	if _, err := w.stream.Publish(ctx, DeadLetterStream, dead); err != nil {
		return err
	}
	return w.stream.Ack(ctx, gateway.WeatherStream, ConsumerGroup, delivery.EntryID)
}
