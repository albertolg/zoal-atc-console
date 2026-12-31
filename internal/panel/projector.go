package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

type ProjectorConfig struct {
	Consumer string
	// Interval bounds how often one flight's tiles are refreshed. The gateway
	// already throttles what reaches the stream; this bounds what reaches a
	// sim's browser, which is drawing them inside a frame budget.
	Interval time.Duration
	BayFor   time.Duration
	event.Pace
	Now func() time.Time
}

// Projector keeps the panel's tiles current.
//
// The panel is fed by push and never polls, so a tile that nothing is pushed to
// shows a dash for the whole flight. The projector sends what the console
// already knows (the aircraft's position report, its callsign, and how many
// aircraft the facility is working) to the socket holding that flight.
//
// It reads the telemetry stream through a consumer group of its own, so a panel
// falling behind does not delay surveillance.
type Projector struct {
	flights *flight.Flights
	stream  event.Stream
	config  ProjectorConfig
	log     *slog.Logger

	late event.Late

	mu    sync.Mutex
	shown map[string]time.Time
	// counting guards bay, and is held while it is counted, so that flights due
	// at the same moment share one count.
	counting sync.Mutex
	bay      bay
}

func NewProjector(flights *flight.Flights, stream event.Stream,
	cfg ProjectorConfig, log *slog.Logger) (*Projector, error) {
	if flights == nil || stream == nil {
		return nil, fmt.Errorf("panel: the flight projection and an event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("panel: projector consumer is required")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Second
	}
	if cfg.BayFor <= 0 {
		cfg.BayFor = 5 * time.Second
	}
	cfg.Pace = cfg.Pace.Or(64)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Projector{
		flights: flights, stream: stream, config: cfg, log: log,
		shown: map[string]time.Time{},
	}, nil
}

// tileLanes is how many flights' tiles are drawn at once. Nearly all of the work
// is waiting on Redis.
const tileLanes = 16

func (p *Projector) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: ProjectorGroup,
		Consumer: p.config.Consumer, Pace: p.config.Pace,
	}).FollowByFlight(ctx, p.stream, tileLanes, gateway.ReportedFlight, p.Process)
}

const ProjectorGroup = "panel-projectors"

// The events the panel's own tiles are keyed on. They are wire contracts with
// the shipped client's page, which caches by name and re-renders on arrival.
const (
	TelemetryEvent = "telemetry"
	FlightEvent    = "flight_snapshot"
	FacilityEvent  = "facility_snapshot"
)

// bay is the facility count, cached. Counting every flight for every position
// report would cost a Redis scan per aircraft per half second for a number that
// changes only when somebody connects or leaves.
type bay struct {
	count int
	at    time.Time
}

// Process turns the last of one flight's waiting position reports into what the
// panel shows. An aircraft the console flies has nobody looking at a panel.
//
// Always acknowledged: a report that could not be rendered is replaced by the
// next one, and holding the queue for it would delay other aircraft's tiles.
func (p *Projector) Process(ctx context.Context, deliveries []event.Delivery) error {
	entries := make([]string, 0, len(deliveries))
	var newest gateway.TelemetryReport
	for _, delivery := range deliveries {
		entries = append(entries, delivery.EntryID)
		report, ok := event.Read[gateway.TelemetryReport](delivery.Event, event.TypePluginTelemetry)
		if !ok || report.FlightID == "" || report.State == nil {
			continue
		}
		if newest.FlightID == "" || report.ObservedAt.After(newest.ObservedAt) {
			newest = report
		}
	}
	if newest.FlightID != "" && !flight.Simulated(newest.FlightID) && p.due(newest.FlightID) {
		p.show(ctx, newest)
	}
	if err := p.stream.Ack(ctx, gateway.TelemetryStream, ProjectorGroup, entries...); err != nil {
		return err
	}
	now := time.Now()
	p.late.Finished(deliveries, now)
	p.late.Say(now, p.log, "panel tiles are behind: position reports waited to be drawn")
	return nil
}

// show sends one flight everything the panel's tiles are drawn from.
func (p *Projector) show(ctx context.Context, report gateway.TelemetryReport) {
	p.send(ctx, report.FlightID, TelemetryEvent, tilesFor(report))
	if record, found, err := p.flights.Get(ctx, report.FlightID); err == nil && found {
		p.send(ctx, report.FlightID, FlightEvent, map[string]any{
			"hasSession": true,
			// The callsign the facility will use, which is the filed one when a
			// plan named it, so the pilot can notice a wrong one early.
			"callsign": record.Callsign,
		})
	}
	p.send(ctx, report.FlightID, FacilityEvent, map[string]any{"count": p.aircraft(ctx)})
}

// due rate-limits one flight's tiles.
func (p *Projector) due(flightID string) bool {
	now := p.config.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	if last, seen := p.shown[flightID]; seen && now.Sub(last) < p.config.Interval {
		return false
	}
	p.shown[flightID] = now
	return true
}

// aircraft is how many the facility is working, counted rarely and remembered.
func (p *Projector) aircraft(ctx context.Context) int {
	p.counting.Lock()
	defer p.counting.Unlock()
	now := p.config.Now()
	if now.Sub(p.bay.at) < p.config.BayFor {
		return p.bay.count
	}
	records, err := p.flights.List(ctx)
	if err != nil {
		return 0
	}
	count := 0
	for _, record := range records {
		if record.Connected {
			count++
		}
	}
	p.bay = bay{count: count, at: now}
	return count
}

// tilesFor is the aircraft's own report, in the names the page renders.
//
// The values are the simulator's own. The traffic feed's status is carried
// through because "unavailable" and "known_empty" differ: a count shown for
// both would report an empty sky when the feed is missing.
func tilesFor(report gateway.TelemetryReport) map[string]any {
	state := report.State
	surveillance := state.TrafficStatus
	if surveillance == wire.TrafficKnownEmpty {
		// The page shows a count only for "current"; an empty sky it can see is
		// a count of zero rather than a word.
		surveillance = "current"
	}
	return map[string]any{
		"frequencyMhz":   activeFrequency(state),
		"standbyMhz":     state.COM1StandbyMHz,
		"altitudeFtMsl":  state.AltitudeFtMSL,
		"heightAglFt":    state.HeightAGLFt,
		"groundspeedKts": state.GroundspeedKts,
		"headingDeg":     state.HeadingTrueDeg,
		"onGround":       state.OnGround,
		"airport":        state.AirportID,
		"surveillance":   surveillance,
		"trafficCount":   len(state.Traffic),
	}
}

// activeFrequency is the radio the pilot is actually transmitting on, which is
// the one the panel labels COM1 whichever box it is.
func activeFrequency(state *wire.TelemetrySnapshot) float64 {
	if state.ActiveCOM == 2 {
		return state.COM2FreqMHz
	}
	return state.COM1FreqMHz
}

func (p *Projector) send(ctx context.Context, flightID, name string, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	envelope, err := gateway.NewEgressEnvelope(
		"panel:"+name+":"+flightID+":"+p.config.Now().UTC().Format(time.RFC3339Nano),
		p.config.Now(), flightID, 0, wire.NewGUIEvent(name, body))
	if err != nil {
		p.log.Warn("panel tile not built", "flight_id", flightID, "event", name, "error", err)
		return
	}
	if _, err := p.stream.Publish(ctx, gateway.EgressStream(flightID), envelope); err != nil {
		p.log.Warn("panel tile not sent", "flight_id", flightID, "event", name, "error", err)
	}
}
