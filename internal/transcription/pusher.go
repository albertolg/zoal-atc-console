package transcription

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Flights is who is flying, and what they are tuned to.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
	List(ctx context.Context) ([]flight.Record, error)
}

// DefaultInterval is how often the prompt an aircraft transcribes with is
// looked at again. A pilot retunes or is handed on far less often than this.
const DefaultInterval = 2 * time.Second

// SituationSource is what the console holds about a flight, for its prompt.
type SituationSource interface {
	Situation(ctx context.Context, flightID string, channel contract.FrequencyHz) (Situation, error)
}

// PusherConfig tunes the pusher.
type PusherConfig struct {
	// Interval is how often every aircraft's prompt is looked at again. Zero
	// is DefaultInterval.
	Interval time.Duration
	Now      func() time.Time
}

// Pusher sends an aircraft that transcribes for itself the prompt this
// console would have transcribed its turns with.
//
// The prompt is the whole of what the console's own transcriber knew that a
// generic model does not: the callsign and how it is said, the stations on the
// field and their channels, the places, the runways and the filed route. With
// the generic prompt a recorded flight was heard as "C21", "Montreux Center" and
// "HA BBS7"; an aircraft transcribing in the cockpit would hear the same unless
// it is told. It is built by the same join, for the channel the aircraft is
// tuned to now, and sent again only when it changes.
type Pusher struct {
	flights    Flights
	situations SituationSource
	stream     event.Stream
	config     PusherConfig
	log        *slog.Logger

	mu   sync.Mutex
	sent map[string]string
}

func NewPusher(flights Flights, situations SituationSource, stream event.Stream, cfg PusherConfig, log *slog.Logger) (*Pusher, error) {
	if flights == nil || situations == nil || stream == nil {
		return nil, fmt.Errorf("transcription: flights, situations and an event stream are required")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultInterval
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Pusher{flights: flights, situations: situations, stream: stream, config: cfg, log: log}, nil
}

// Run looks at every aircraft's prompt on the interval until the context ends.
func (c *Pusher) Run(ctx context.Context) error {
	ticker := time.NewTicker(c.config.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if err := c.push(ctx); err != nil && ctx.Err() == nil {
			c.log.Warn("transcription context not sent", "error", err)
		}
	}
}

// push sends every connected aircraft that declared local transcription the
// prompt it should be using, where that is not the one it was last sent.
func (c *Pusher) push(ctx context.Context) error {
	records, err := c.flights.List(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		if !record.Connected || !record.Can(wire.CapabilityLocalSTT) {
			continue
		}
		situation, err := c.situations.Situation(ctx, record.ID, record.ActiveFrequencyHz)
		if err != nil {
			c.log.Debug("transcription context unavailable", "flight_id", record.ID, "error", err)
			continue
		}
		prompt := Prompt(situation)
		language := Language(situation)
		// Keyed on the connection's epoch as well, so a reconnected aircraft
		// that has forgotten its prompt is sent it again.
		key := record.ID + "@" + strconv.FormatUint(record.Epoch, 10)
		said := language + "\n" + prompt
		c.mu.Lock()
		unchanged := c.sent[key] == said
		c.mu.Unlock()
		if unchanged {
			continue
		}
		now := c.config.Now()
		envelope, err := gateway.NewEgressEnvelope(
			record.ID+":stt-context:"+strconv.FormatInt(now.UnixMilli(), 10), now,
			record.ID, record.Epoch, &wire.STTContext{Type: wire.TypeSTTContext, Language: language, Prompt: prompt})
		if err != nil {
			return err
		}
		if _, err := c.stream.Publish(ctx, gateway.EgressStream(record.ID), envelope); err != nil {
			return err
		}
		c.mu.Lock()
		if c.sent == nil {
			c.sent = map[string]string{}
		}
		c.sent[key] = said
		c.mu.Unlock()
		c.log.Debug("transcription context sent", "flight_id", record.ID, "epoch", record.Epoch,
			"frequency_hz", record.ActiveFrequencyHz)
	}
	return nil
}
