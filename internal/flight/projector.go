package flight

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// ConsumerGroup is the projection's own group. It is separate from every other
// subscriber's, so a component that falls behind holds nobody else up.
const ConsumerGroup = "flight-projection"

// ProjectorConfig configures one projection worker.
type ProjectorConfig struct {
	Consumer string
	event.Pace
	// Trails, when set, has the projection keep each flight's trail as well.
	Trails Trails
	// Airports, when set, has the projection record each airport under the
	// console's identifier for it. Without it the simulator's is recorded as
	// reported.
	Airports Airports
}

// Projector reduces the gateway's presence and telemetry streams into the
// flight record. It decides nothing and publishes nothing.
type Projector struct {
	store    Store
	config   ProjectorConfig
	stream   event.Stream
	log      *slog.Logger
	trails   Trails
	airports Airports
	late     event.Late
}

func NewProjector(store Store, stream event.Stream, cfg ProjectorConfig, log *slog.Logger) (*Projector, error) {
	if store == nil || stream == nil {
		return nil, fmt.Errorf("flight: projection store and event stream are required")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("flight: projection consumer name is required")
	}
	cfg.Pace = cfg.Pace.Or(128)
	if log == nil {
		log = slog.Default()
	}
	return &Projector{store: store, stream: stream, config: cfg, log: log, trails: cfg.Trails, airports: cfg.Airports}, nil
}

// Run follows both streams until the context ends.
//
// They are followed separately because they are separately paced: position
// reports are far more frequent than connection events, and in one queue the
// rare ones would wait behind the common ones.
func (p *Projector) Run(ctx context.Context) error {
	var loops []func(context.Context) error
	streams := []string{gateway.PresenceStream, gateway.TelemetryStream, turn.CompletedStream}
	if p.trails != nil {
		streams = append(streams, SessionEndedStream)
	}
	for _, stream := range streams {
		loops = append(loops, func(ctx context.Context) error { return p.follow(ctx, stream) })
	}
	return event.Together(ctx, loops...)
}

// reportLanes is how many flights' position reports are taken in at once.
const reportLanes = 16

func (p *Projector) follow(ctx context.Context, stream string) error {
	reading := event.Subscription{
		Stream: stream, Group: ConsumerGroup,
		Consumer: p.config.Consumer + "-" + stream, Pace: p.config.Pace,
	}
	if stream == gateway.TelemetryStream {
		// One entry per aircraft every two seconds, and only one flight's need
		// be in order. Nothing is lost between two writers of one record: each
		// stream writes fields of its own, and the store refuses a position,
		// a turn count or a connection older than the one it holds.
		return reading.FollowByFlight(ctx, p.stream, reportLanes, gateway.ReportedFlight, p.observeNewest)
	}
	return reading.Follow(ctx, p.stream, func(ctx context.Context, deliveries []event.Delivery) error {
		return p.applyAll(ctx, stream, deliveries)
	})
}

// observeNewest takes the last of one flight's waiting position reports into
// its record, so that a projection that has fallen behind has as much to do as
// there are flights and not as there are reports. The record is where the
// flight is now; what is lost of where it was is a dot on its trail.
func (p *Projector) observeNewest(ctx context.Context, deliveries []event.Delivery) error {
	entries := make([]string, 0, len(deliveries))
	var newest Observation
	var from string
	for _, delivery := range deliveries {
		entries = append(entries, delivery.EntryID)
		if delivery.Event.Type != event.TypePluginTelemetry {
			continue
		}
		var report gateway.TelemetryReport
		err := json.Unmarshal(delivery.Event.Payload, &report)
		var observation Observation
		if err == nil {
			observation, err = observationFrom(report)
		}
		if err != nil {
			p.skipped(gateway.TelemetryStream, delivery.Event.ID, err)
			continue
		}
		if from == "" || observation.ObservedAt.After(newest.ObservedAt) {
			newest, from = observation, delivery.Event.ID
		}
	}
	if from != "" {
		if err := p.observe(ctx, newest); err != nil {
			p.skipped(gateway.TelemetryStream, from, err)
		}
	}
	if err := p.stream.Ack(ctx, gateway.TelemetryStream, ConsumerGroup, entries...); err != nil {
		return err
	}
	now := time.Now()
	p.late.Finished(deliveries, now)
	p.late.Say(now, p.log, "flight records are behind: position reports waited to be read")
	return nil
}

func (p *Projector) observe(ctx context.Context, observation Observation) error {
	observation.AirportID = p.currentAirport(ctx, observation.AirportID)
	if err := p.store.Observe(ctx, observation); err != nil {
		return err
	}
	if p.trails != nil {
		own := observation.Ownship
		// The trail is a picture for an operator; one it cannot extend
		// costs a dot on a map, never the flight record.
		if err := p.trails.Extend(ctx, observation.FlightID, TrailPoint{
			At: observation.ObservedAt, LatitudeDeg: own.LatitudeDeg, LongitudeDeg: own.LongitudeDeg,
			AltitudeFtMSL: own.AltitudeFtMSL, GroundspeedKts: own.GroundspeedKts, OnGround: own.OnGround,
		}); err != nil {
			p.log.Debug("flight trail not extended", "flight_id", observation.FlightID, "error", err)
		}
	}
	return nil
}

// skipped says an entry was not applied. One that cannot be read must not wedge
// the queue behind it: it is logged and acknowledged, and the next report
// re-establishes the truth.
func (p *Projector) skipped(stream, eventID string, err error) {
	p.log.Warn("flight projection skipped an entry", "stream", stream, "event_id", eventID, "error", err)
}

func (p *Projector) applyAll(ctx context.Context, stream string, deliveries []event.Delivery) error {
	for _, delivery := range deliveries {
		if err := p.apply(ctx, delivery.Event); err != nil {
			p.skipped(stream, delivery.Event.ID, err)
		}
		if err := p.stream.Ack(ctx, stream, ConsumerGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

func (p *Projector) apply(ctx context.Context, envelope event.Envelope) error {
	switch envelope.Type {
	case event.TypePluginConnected:
		var connected gateway.Connected
		if err := json.Unmarshal(envelope.Payload, &connected); err != nil {
			return err
		}
		if err := p.store.Opened(ctx, connected.FlightID, connected.InstallationID, connected.Epoch, connected.At); err != nil {
			return err
		}
		// Every connection, so an older client reconnecting in place of a
		// newer one is not offered what it cannot use.
		return p.store.Capable(ctx, connected.FlightID, connected.Epoch, connected.Capabilities,
			contract.LanguageOf(connected.Language))

	case event.TypePluginDisconnected:
		var gone gateway.Disconnected
		if err := json.Unmarshal(envelope.Payload, &gone); err != nil {
			return err
		}
		return p.store.Closed(ctx, gone.FlightID, gone.Epoch, gone.At)

	case event.TypeTurnCompleted:
		// Every transmission the aircraft made, spoken or typed, counts towards
		// "has the pilot spoken since?". Redelivery is a fence on the same
		// ordinal.
		var completed turn.Completed
		if err := json.Unmarshal(envelope.Payload, &completed); err != nil {
			return err
		}
		if completed.FlightID == "" || completed.Ordinal == 0 {
			return nil
		}
		var keyed Keyed
		if radio := completed.Radio; radio.Certain && radio.FrequencyHz != 0 && !radio.ObservedAt.IsZero() {
			keyed = Keyed{FrequencyHz: radio.FrequencyHz, At: radio.ObservedAt}
		}
		return p.store.Captured(ctx, completed.FlightID, completed.Ordinal, keyed)

	case event.TypeFlightSessionEnded:
		if p.trails == nil {
			return nil
		}
		var ended SessionEnded
		if err := json.Unmarshal(envelope.Payload, &ended); err != nil {
			return err
		}
		if ended.FlightID == "" {
			return nil
		}
		return p.trails.Forget(ctx, ended.FlightID)
	}
	return nil
}

// observationFrom is the one place the shipped wire representation is converted
// into the console's own. Floating-point MHz stops here.
func observationFrom(report gateway.TelemetryReport) (Observation, error) {
	if report.State == nil {
		return Observation{}, fmt.Errorf("flight: telemetry for %s carries no state", report.FlightID)
	}
	// The simulator says which radio is active. When it does not, COM1 is
	// taken as the aircraft's default.
	mhz := report.State.COM1FreqMHz
	if report.State.ActiveCOM == 2 {
		mhz = report.State.COM2FreqMHz
	}
	channel, err := frequency.FromMHz(mhz)
	if err != nil {
		return Observation{}, err
	}
	record := Observation{
		FlightID:          report.FlightID,
		Callsign:          strings.TrimSpace(report.State.Callsign),
		AircraftType:      strings.ToUpper(strings.TrimSpace(report.State.ICAOType)),
		ModeS:             report.State.ModeS,
		ActiveFrequencyHz: channel,
		AirportID:         report.State.AirportID,
		ObservedAt:        report.ObservedAt,
		Ownship: contract.AircraftState{
			LatitudeDeg:    report.State.LatitudeDeg,
			LongitudeDeg:   report.State.LongitudeDeg,
			AltitudeFtMSL:  report.State.AltitudeFtMSL,
			GroundspeedKts: report.State.GroundspeedKts,
			HeadingDeg:     report.State.HeadingTrueDeg,
			// What a terrain alert flies the aircraft on at.
			VerticalSpeedFpm: verticalSpeed(report.State.VerticalSpeedFPM),
			OnGround:         report.State.OnGround,
			SquawkCode:       report.State.TransponderCode,
			// Negative is the simulator reporting a parked aircraft with a
			// sensor that reads below zero, not a speed.
			IndicatedAirspeedKts: max(report.State.IndicatedAirspeedKts, 0),
			AircraftType:         strings.ToUpper(strings.TrimSpace(report.State.ICAOType)),
		},
	}
	if pressure := report.State.PressureAltitudeFt; pressure != nil && !math.IsNaN(*pressure) &&
		!math.IsInf(*pressure, 0) && *pressure > -2000 && *pressure < 100000 {
		record.Ownship.PressureAltitudeFt = *pressure
		record.Ownship.PressureAltitudeKnown = true
	}
	record.Ownship.Cockpit = cockpitOf(report.State)
	return record, nil
}

// verticalSpeed is the reported rate of climb, or zero for one no aircraft
// flies at: a simulator placing an aircraft reports the jump as a rate.
func verticalSpeed(fpm float64) float64 {
	if math.IsNaN(fpm) || math.Abs(fpm) > 20000 {
		return 0
	}
	return fpm
}

// cockpitOf is what the instruments are set to, each reading kept only where
// the aircraft sent one and it is a value an instrument can show. The
// transponder's mode is in every frame the shipped client sends, so a cockpit
// exists whenever there is a frame; the other readings are additive.
func cockpitOf(state *wire.TelemetrySnapshot) *contract.Cockpit {
	if state == nil {
		return nil
	}
	within := func(value *float64, low, high float64) *float64 {
		if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) || *value < low || *value > high {
			return nil
		}
		kept := *value
		return &kept
	}
	mode := state.TransponderMode
	// Wind and temperature are in every frame the shipped client sends.
	windDirection, windSpeed, temperature := state.WindDirectionDeg, state.WindSpeedKt, state.TemperatureC
	return &contract.Cockpit{
		SelectedAltitudeFt: within(state.SelectedAltitudeFt, -2000, 100000),
		BaroSettingInHg:    within(state.BaroSettingInHg, 25, 33),
		SelectedHeadingDeg: within(state.SelectedHeadingDeg, 0, 360),
		TransponderMode:    &mode,
		WindDirectionDeg:   within(&windDirection, 0, 360),
		WindSpeedKts:       within(&windSpeed, 0, 400),
		TemperatureC:       within(&temperature, -100, 60),
	}
}
