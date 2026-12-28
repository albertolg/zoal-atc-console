package transmission

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// AcknowledgeGroup is the consumer group following what aircraft did with the
// transmissions they were sent.
const AcknowledgeGroup = "transmission-acknowledgements"

// Acknowledge follows the aircraft's delivery reports back to the controller
// that spoke.
//
// This lets a controller commit semantic state on the pilot having heard
// something rather than on the console having said it.
func (w *Worker) Acknowledge(ctx context.Context, deliveries []event.Delivery) error {
	for _, delivery := range deliveries {
		if err := w.acknowledge(ctx, delivery); err != nil {
			return err
		}
		if err := w.stream.Ack(ctx, gateway.DeliveryStream, AcknowledgeGroup, delivery.EntryID); err != nil {
			return err
		}
	}
	return nil
}

// FollowAcknowledgements runs the acknowledgement loop until the context ends.
func (w *Worker) FollowAcknowledgements(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.DeliveryStream, Group: AcknowledgeGroup,
		Consumer: w.config.Consumer + "-acks", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, w.Acknowledge)
}

func (w *Worker) acknowledge(ctx context.Context, delivery event.Delivery) error {
	envelope := delivery.Event
	if envelope.Type != event.TypeDeliveryResult {
		return nil
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		// The controller will time out waiting for this acknowledgement, which
		// is the safe outcome and an unexplained one unless it is said here.
		w.log.Warn("acknowledgement not returned to the controller",
			"event_id", envelope.ID, "flight_id", envelope.FlightID,
			"error", event.UnsupportedSchema("delivery result", envelope.SchemaVersion))
		return nil
	}
	var result gateway.DeliveryResult
	if err := json.Unmarshal(envelope.Payload, &result); err != nil {
		w.log.Warn("undecodable delivery result", "event_id", envelope.ID, "error", err)
		return nil
	}
	if result.HeardID != "" {
		// Something overheard played in this cockpit, which an AI aircraft on
		// the channel is waiting on.
		if w.hearings == nil {
			return nil
		}
		return w.hearings.Heard(ctx, result.HeardID, result.FlightID)
	}
	if result.Generation == 0 {
		// The client sends no acknowledgement for generation zero, so there is
		// nothing this could be attributed to.
		return nil
	}

	record, found, err := w.ledger.Sent(ctx, result.FlightID, result.Generation)
	if err != nil {
		return err
	}
	if !found {
		// The ledger entry aged out. The controller does not learn the fate of
		// that one transmission.
		w.log.Debug("delivery result has no queued transmission",
			"flight_id", result.FlightID, "generation", result.Generation)
		return nil
	}
	if w.hearings != nil {
		// The pilot it was for has heard it, or never will.
		if err := w.hearings.Heard(ctx, record.TransmissionID, result.FlightID); err != nil {
			return err
		}
	}
	if result.OK && record.Readback && w.occupancy != nil && record.Station.FrequencyHz != 0 &&
		(!flight.Simulated(result.FlightID) || w.audible(ctx, result.FlightID, record.Station.FrequencyHz, w.config.Now())) {
		// Heard, and owed back: everybody else, the controller included, leaves
		// the channel to the readback until the window ends or the aircraft
		// calls. Kept only where a real pilot can hear the channel, since
		// between the console's own aircraft the readback comes when it is
		// decided.
		if err := w.occupancy.Occupy(ctx, record.Station.FrequencyHz,
			w.siteOf(ctx, result.FlightID, record.Station.ID), frequency.ReadbackHolder(result.FlightID),
			w.config.Now().Add(frequency.ReadbackWindow)); err != nil {
			w.log.Debug("readback window not kept", "flight_id", result.FlightID, "error", err)
		}
	}

	w.heard(delivery, result, record)

	input := contract.Input{
		EventID:    record.TransmissionID + ":delivery-" + strconv.FormatUint(result.Generation, 10),
		Kind:       contract.InputDeliveryResult,
		OccurredAt: result.At,
		Flight:     w.flightOf(ctx, result.FlightID, record.Station.FrequencyHz),
		Station:    record.Station,
		Delivery: &contract.DeliveryResult{
			TransmissionID: record.TransmissionID,
			Delivered:      result.OK,
			Reason:         reasonFor(result),
			Generation:     result.Generation,
		},
	}
	if input.OccurredAt.IsZero() {
		input.OccurredAt = w.config.Now()
	}
	controllerInput, err := atcruntime.NewControllerInputEnvelope(input)
	if err != nil {
		w.log.Error("could not build delivery input",
			"flight_id", result.FlightID, "transmission_id", record.TransmissionID, "error", err)
		return nil
	}
	controllerInput.Trace(envelope)
	if strings.TrimSpace(record.TurnID) != "" {
		// The aircraft acknowledged a generation, which is all it knows. The
		// ledger remembers which turn that generation was answering, so the
		// pilot's readback rejoins its own chain instead of starting one.
		controllerInput.CorrelationID = record.TurnID
	}
	if _, err := w.stream.Publish(ctx, atcruntime.InputStreamFor(record.Role, controllerInput.FlightID), controllerInput); err != nil {
		return err
	}
	w.log.Debug("delivery result returned to the controller",
		"flight_id", result.FlightID, "role", record.Role,
		"transmission_id", record.TransmissionID, "delivered", result.OK)
	return nil
}

// undelivered tells the controller that spoke that the pilot did not hear it.
//
// A transmission this worker would not send is a delivery that failed, and the
// controller is owed the same answer the aircraft gives when it could not play
// one. Without it a role waits for a readback of words the pilot never heard.
// Every role undoes what it said on a failed delivery and says nothing, so this
// cannot start a conversation.
//
// It is false where the transmission turns out to be settled, or another
// console's to settle (Airtime.Settle).
func (w *Worker) undelivered(ctx context.Context, waiting Waiting, outcome atcruntime.OutcomeEvent, record flight.Record, reason string) (bool, error) {
	transmission := *outcome.Outcome.Transmission
	input := contract.Input{
		EventID:    transmission.ID + ":undelivered",
		Kind:       contract.InputDeliveryResult,
		OccurredAt: w.config.Now(),
		Flight: contract.FlightView{
			ID: outcome.FlightID, ActiveFrequencyHz: transmission.FrequencyHz,
			Callsign: record.Callsign, Language: record.Language,
			Datalink: record.Can(wire.CapabilityDatalink),
		},
		Station: contract.StationView{
			ID: transmission.StationID, Facility: outcome.Facility,
			Role: outcome.Role, FrequencyHz: transmission.FrequencyHz,
		},
		Delivery: &contract.DeliveryResult{
			TransmissionID: transmission.ID,
			Reason:         reason,
		},
	}
	controllerInput, err := atcruntime.NewControllerInputEnvelope(input)
	if err != nil {
		w.log.Error("could not build delivery input",
			"flight_id", outcome.FlightID, "transmission_id", transmission.ID, "error", err)
		return true, nil
	}
	controllerInput.Trace(waiting.Decided)
	return w.settle(ctx, waiting, FateUnsaid, atcruntime.InputStreamFor(outcome.Role, controllerInput.FlightID), controllerInput)
}

// stale tells the controller that a transmission went unsaid because its words
// stopped being true while it waited for the channel. Like undelivered, it is
// false where that is not so or not this console's to say.
func (w *Worker) stale(ctx context.Context, waiting Waiting, outcome atcruntime.OutcomeEvent) (bool, error) {
	return w.unsaid(ctx, waiting, outcome, "transmission not said, out of date before the channel was free")
}

// unsaid tells the controller that a transmission in line was never said and is to be
// decided again, and logs why.
func (w *Worker) unsaid(ctx context.Context, waiting Waiting, outcome atcruntime.OutcomeEvent, why string) (bool, error) {
	transmission := *outcome.Outcome.Transmission
	record, _, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil {
		return false, err
	}
	settled, err := w.undelivered(ctx, waiting, outcome, record, contract.DeliveryStale)
	if err != nil || !settled {
		return false, err
	}
	w.log.Info(why,
		"flight_id", outcome.FlightID, "role", outcome.Role, "station", transmission.StationID,
		"transmission_id", transmission.ID, "category", transmission.Category,
		"waited", w.config.Now().Sub(waiting.Decided.OccurredAt).Round(time.Second))
	return true, nil
}

// reasonNotListening is a transmission never sent, because the aircraft was
// not on the channel or not heard from recently enough to be.
const reasonNotListening = "aircraft_not_listening_on_frequency"

// heard logs one line per acknowledged transmission with every hop it
// crossed, the one place all of them are known. The acknowledgement is timed
// by its own entry on the store's clock rather than by the client's, because
// the aircraft's clock is a different machine's.
func (w *Worker) heard(delivery event.Delivery, result gateway.DeliveryResult, record Record) {
	at, ok := delivery.WrittenAt()
	if !ok {
		at = w.config.Now()
	}
	playback := time.Duration(result.EstimatedDurationMS) * time.Millisecond
	w.log.Info("transmission heard", append([]any{
		"flight_id", result.FlightID, "role", record.Role, "station", record.Station.ID,
		"generation", result.Generation, "turn_id", record.TurnID,
		"transmission_id", record.TransmissionID, "delivered", result.OK,
	}, record.Timing.hops(record.QueuedAt, at, playback)...)...)
}

// reasonFor turns the client's acknowledgement detail into something a
// controller can read without knowing the wire protocol.
func reasonFor(result gateway.DeliveryResult) string {
	if result.OK {
		return ""
	}
	if !result.SpeechAPICalled {
		return "aircraft_speech_unavailable"
	}
	return fmt.Sprintf("aircraft_reported_failure:%s", result.AckBasis)
}

// flightOf is the flight a delivery result is about, as a controller sees it:
// its callsign and the language its pilot chose, where the flight record can be
// read. The menu a controller publishes after this input, the readback button
// included, is worded with both.
func (w *Worker) flightOf(ctx context.Context, flightID string, channel contract.FrequencyHz) contract.FlightView {
	view := contract.FlightView{ID: flightID, ActiveFrequencyHz: channel}
	if record, found, err := w.flights.Get(ctx, flightID); err == nil && found {
		view.Callsign, view.Language = record.Callsign, record.Language
	}
	return view
}
