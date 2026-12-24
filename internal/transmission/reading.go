package transmission

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Asking the aircraft (docs/architecture/lookups.md, the cockpit).
//
// A controller that needs a reading the aircraft does not stream asks for it
// in its outcome (Outcome.Queries). This carries the query to the aircraft as
// the client's own telemetry_query, which every shipped client answers, and
// carries the answer back to the controller that asked as an
// InputAircraftReading, the way an acknowledgement goes back to the
// controller that spoke. Reading only: the client reads datarefs and changes
// nothing.

// ReadingGroup is the consumer group following the aircraft's answers.
const ReadingGroup = "aircraft-readings"

// QueryRecord is who asked the aircraft what, kept until it answers.
type QueryRecord struct {
	FlightID string               `json:"flight_id"`
	QueryID  uint64               `json:"query_id"`
	CallID   string               `json:"call_id"`
	Role     contract.Role        `json:"role"`
	Station  contract.StationView `json:"station"`
	TurnID   string               `json:"turn_id,omitempty"`
	AskedAt  time.Time            `json:"asked_at"`
}

// Queries remembers who asked the aircraft what.
type Queries interface {
	Asked(ctx context.Context, record QueryRecord) error
	Answered(ctx context.Context, flightID string, queryID uint64) (QueryRecord, bool, error)
}

// QueryID is the number the client correlates a query by: stable for one call,
// and inside a JSON number's exact range.
func QueryID(callID string) uint64 {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(callID))
	return hash.Sum64() & (1<<53 - 1)
}

// ask sends an outcome's queries to its aircraft.
func (w *Worker) ask(ctx context.Context, decided event.Envelope, outcome atcruntime.OutcomeEvent) error {
	if w.queries == nil {
		w.log.Warn("aircraft query not sent: no query store", "flight_id", outcome.FlightID, "role", outcome.Role)
		return nil
	}
	record, found, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil {
		return err
	}
	if !found || !record.Connected {
		w.log.Info("aircraft query not sent, aircraft not connected",
			"flight_id", outcome.FlightID, "role", outcome.Role)
		return nil
	}
	now := w.config.Now()
	for _, query := range outcome.Outcome.Queries {
		queryID := QueryID(query.ID)
		if err := w.queries.Asked(ctx, QueryRecord{
			FlightID: outcome.FlightID, QueryID: queryID, CallID: query.ID, Role: outcome.Role,
			Station: contract.StationView{ID: outcome.StationID, Facility: outcome.Facility, Role: outcome.Role},
			TurnID:  decided.CorrelationID, AskedAt: now,
		}); err != nil {
			return err
		}
		envelope, err := gateway.NewEgressEnvelope(query.ID+":query", now, outcome.FlightID, record.Epoch,
			&wire.TelemetryQuery{Type: wire.TypeTelemetryQuery, QueryID: queryID, Datarefs: query.Datarefs})
		if err != nil {
			w.log.Error("aircraft query could not be encoded", "flight_id", outcome.FlightID, "error", err)
			continue
		}
		envelope.Trace(decided)
		if _, err := w.stream.Publish(ctx, gateway.EgressStream(outcome.FlightID), envelope); err != nil {
			return err
		}
		w.log.Info("aircraft query sent", "flight_id", outcome.FlightID, "role", outcome.Role,
			"query_id", queryID, "datarefs", strings.Join(query.Datarefs, ","))
	}
	return nil
}

// Readings follows the aircraft's answers back to the controllers that asked.
func (w *Worker) Readings(ctx context.Context, deliveries []event.Delivery) error {
	for _, delivery := range deliveries {
		if err := w.reading(ctx, delivery.Event); err != nil {
			return err
		}
		if err := w.stream.Ack(ctx, gateway.ReadingStream, ReadingGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

// FollowReadings runs the reading loop until the context ends.
func (w *Worker) FollowReadings(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.ReadingStream, Group: ReadingGroup,
		Consumer: w.config.Consumer + "-readings", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, w.Readings)
}

func (w *Worker) reading(ctx context.Context, envelope event.Envelope) error {
	if envelope.Type != event.TypeAircraftReading || w.queries == nil {
		return nil
	}
	var answer gateway.AircraftReading
	if err := json.Unmarshal(envelope.Payload, &answer); err != nil {
		w.log.Warn("undecodable aircraft reading", "event_id", envelope.ID, "error", err)
		return nil
	}
	asked, found, err := w.queries.Answered(ctx, answer.FlightID, answer.QueryID)
	if err != nil {
		return err
	}
	if !found {
		w.log.Debug("aircraft reading answers no query this console remembers",
			"flight_id", answer.FlightID, "query_id", answer.QueryID)
		return nil
	}
	input := contract.Input{
		EventID: asked.CallID + ":reading", Kind: contract.InputAircraftReading, OccurredAt: answer.At,
		Flight:  w.flightOf(ctx, answer.FlightID, 0),
		Station: asked.Station,
		Reading: &contract.AircraftReading{ID: asked.CallID, Values: answer.Values, At: answer.At},
	}
	if input.OccurredAt.IsZero() {
		input.OccurredAt = w.config.Now()
	}
	controllerInput, err := atcruntime.NewControllerInputEnvelope(input)
	if err != nil {
		w.log.Error("could not build reading input", "flight_id", answer.FlightID, "error", err)
		return nil
	}
	controllerInput.Trace(envelope)
	if asked.TurnID != "" {
		controllerInput.CorrelationID = asked.TurnID
	}
	_, err = w.stream.Publish(ctx, atcruntime.InputStreamFor(asked.Role, controllerInput.FlightID), controllerInput)
	return err
}
