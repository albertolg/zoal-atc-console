// Package guidance lights a taxi route in the cockpit: it carries each
// position's surface guidance to the aircraft it is for, as a taxi_route frame
// (#1041).
//
// It decides nothing. The position chose the route, where it stops and when
// the lights go out; the cockpit chooses how much of it to light. A client
// that did not declare taxi_route_v1 is sent nothing, which is every cockpit
// the console flies itself: lights are for a pilot looking out of the window.
package guidance

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Flights says what a flight's client declared it can do.
type Flights interface {
	Get(ctx context.Context, flightID string) (flight.Record, bool, error)
}

type CarrierConfig struct {
	Consumer string
	event.Pace
	Now func() time.Time
}

// Carrier sends every position's guidance to the aircraft it is for.
//
// Sent with no epoch, like a menu, because lights are not a clearance and a
// pilot who reconnected mid-taxi wants them back.
type Carrier struct {
	stream  event.Stream
	flights Flights
	config  CarrierConfig
	log     *slog.Logger
}

func NewCarrier(stream event.Stream, flights Flights, cfg CarrierConfig, log *slog.Logger) (*Carrier, error) {
	if stream == nil || flights == nil {
		return nil, fmt.Errorf("guidance: carrier needs an event stream and the flights")
	}
	if strings.TrimSpace(cfg.Consumer) == "" {
		return nil, fmt.Errorf("guidance: carrier consumer is required")
	}
	cfg.Pace = cfg.Pace.Or(16)
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Carrier{stream: stream, flights: flights, config: cfg, log: log}, nil
}

func (c *Carrier) Run(ctx context.Context) error {
	return (&event.Subscription{
		Stream: atcruntime.ControllerGuidanceStream, Group: CarrierGroup,
		Consumer: c.config.Consumer, Pace: c.config.Pace,
	}).Follow(ctx, c.stream, event.Each(c.Process))
}

const CarrierGroup = "taxi-guidance"

// Frame is a position's guidance as the taxi_route frame carries it.
func Frame(g atcruntime.GuidanceEvent) *wire.TaxiRoute {
	route := wire.TaxiRoute{
		Rev: g.StateVersion, Station: g.StationID, RouteID: g.Guidance.ID,
		Airport: g.Guidance.Airport, DestinationRunway: g.Guidance.DestinationRunway,
		Taxiways: g.Guidance.Taxiways, Destination: g.Guidance.Destination, Scenery: g.Guidance.Scenery,
	}
	if route.Station == "" {
		// A role-wide record, from before positions: the role is the only
		// name the cockpit can match its later frames against.
		route.Station = string(g.Role)
	}
	for _, point := range g.Guidance.Points {
		route.Points = append(route.Points, wire.TaxiRoutePoint{
			LatDeg: point.LatitudeDeg, LonDeg: point.LongitudeDeg, HoldShort: point.HoldShort,
		})
	}
	if len(route.Points) == 0 {
		// Nothing lit: the frame says only whose lights go out.
		route.RouteID, route.Airport, route.Taxiways = "", "", nil
		route.Destination, route.Scenery, route.DestinationRunway = "", "", false
	}
	return wire.NewTaxiRoute(route)
}

func (c *Carrier) Process(ctx context.Context, delivery event.Delivery) error {
	ack := func() error {
		return c.stream.Ack(ctx, atcruntime.ControllerGuidanceStream, CarrierGroup, delivery.EntryID)
	}
	envelope := delivery.Event
	var guidance atcruntime.GuidanceEvent
	if envelope.Type != event.TypeControllerGuidance ||
		json.Unmarshal(envelope.Payload, &guidance) != nil || guidance.FlightID == "" {
		return ack()
	}
	record, found, err := c.flights.Get(ctx, guidance.FlightID)
	if err != nil {
		return err
	}
	if !found || !record.Can(wire.CapabilityTaxiRoute) {
		return ack()
	}
	out, err := gateway.NewEgressEnvelope(
		"taxi-route:"+guidance.FlightID+":"+string(guidance.Role)+":"+envelope.ID+":"+strconv.FormatUint(guidance.StateVersion, 10),
		c.config.Now(), guidance.FlightID, 0, Frame(guidance))
	if err != nil {
		c.log.Warn("taxi route not sent to the cockpit", "flight_id", guidance.FlightID, "error", err)
		return ack()
	}
	out.Trace(envelope)
	if _, err := c.stream.Publish(ctx, gateway.EgressStream(guidance.FlightID), out); err != nil {
		return err
	}
	if !guidance.Guidance.IsZero() {
		c.log.Debug("taxi route sent", "flight_id", guidance.FlightID, "station_id", guidance.StationID,
			"route_id", guidance.Guidance.ID, "points", len(guidance.Guidance.Points))
	}
	return ack()
}
