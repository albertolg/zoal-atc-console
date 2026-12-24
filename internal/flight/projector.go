package flight

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"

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
// They are followed separately because they are separately paced: a position
// report arrives twice a second per flight and a connection event twice a
// flight, and one queue for both would make the rare thing wait behind the
// common one.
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

func (p *Projector) follow(ctx context.Context, stream string) error {
	return (&event.Subscription{
		Stream: stream, Group: ConsumerGroup,
		Consumer: p.config.Consumer + "-" + stream, Pace: p.config.Pace,
	}).Follow(ctx, p.stream, func(ctx context.Context, deliveries []event.Delivery) error {
		return p.applyAll(ctx, stream, deliveries)
	})
}

func (p *Projector) applyAll(ctx context.Context, stream string, deliveries []event.Delivery) error {
	for _, delivery := range deliveries {
		if err := p.apply(ctx, delivery.Event); err != nil {
			// A projection is a convenience, not an authority. One
			// undecodable entry must not wedge the queue behind it; it is
			// logged and acknowledged, and the next report re-establishes the
			// truth anyway.
			p.log.Warn("flight projection skipped an entry",
				"stream", stream, "event_id", delivery.Event.ID, "error", err)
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

	case event.TypePluginTelemetry:
		var report gateway.TelemetryReport
		if err := json.Unmarshal(envelope.Payload, &report); err != nil {
			return err
		}
		observation, err := observationFrom(report)
		if err != nil {
			return err
		}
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
	// The radio a pilot is listening on is the active one, and which of the two
	// is active is the sim's answer, not a guess. When it does not say, COM1 is
	// the aircraft's own default and the only defensible reading.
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
	// The air at the aircraft is in every frame the shipped client sends, and
	// was dropped here until a pilot asked about the winds at their level.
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
