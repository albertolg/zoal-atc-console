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
// This is what lets semantic state commit on the pilot having heard something
// rather than on the console having said it. A controller that assumes delivery
// is a controller that believes it issued a clearance nobody received.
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
		// Something overheard played in this cockpit, which an AI aircraft
		// on the channel is waiting on (#1135).
		if w.hearings == nil {
			return nil
		}
		return w.hearings.Heard(ctx, result.HeardID, result.FlightID)
	}
	if result.Generation == 0 {
		// The client suppresses the acknowledgement entirely for generation
		// zero, so this should not exist. If it does, there is nothing it can
		// be attributed to.
		return nil
	}

	record, found, err := w.ledger.Sent(ctx, result.FlightID, result.Generation)
	if err != nil {
		return err
	}
	if !found {
		// The ledger entry aged out, or another console queued it long enough
		// ago that nothing remembers. Not worth failing over: the controller
		// simply does not learn the fate of that one transmission.
		w.log.Debug("delivery result has no queued transmission",
			"flight_id", result.FlightID, "generation", result.Generation)
		return nil
	}
	if w.hearings != nil {
		// The pilot it was for has heard it, or will not: they no longer
		// hold the frequency (#1138).
		if err := w.hearings.Heard(ctx, record.TransmissionID, result.FlightID); err != nil {
			return err
		}
	}
	if result.OK && record.Readback && w.occupancy != nil && record.Station.FrequencyHz != 0 &&
		(!flight.Simulated(result.FlightID) || w.audible(ctx, result.FlightID, record.Station.FrequencyHz, w.config.Now())) {
		// Kept only where somebody is listening: between the console's own
		// aircraft the readback comes when it is decided.
		// Heard, and owed back: the next voice on the channel is theirs
		// (#1143). Everybody else waits out the window, the controller
		// included; the aircraft's own call ends it.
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
// one. Logging it and nothing else left Approach into Minneapolis waiting for
// the readback of a visual clearance the pilot never heard, re-arming its
// reminder every twenty seconds until the aircraft had landed, and never
// handing it to Tower. Every role already undoes what it said on a failed
// delivery and says nothing, so this cannot start a conversation.
func (w *Worker) undelivered(ctx context.Context, decided event.Envelope, outcome atcruntime.OutcomeEvent, transmission contract.Transmission, record flight.Record, reason string) error {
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
		return nil
	}
	controllerInput.Trace(decided)
	_, err = w.stream.Publish(ctx, atcruntime.InputStreamFor(outcome.Role, controllerInput.FlightID), controllerInput)
	return err
}

// stale tells the controller that a transmission went unsaid because its words
// stopped being true while it waited for the channel.
func (w *Worker) stale(ctx context.Context, waiting Waiting, outcome atcruntime.OutcomeEvent) error {
	transmission := *outcome.Outcome.Transmission
	record, _, err := w.flights.Get(ctx, outcome.FlightID)
	if err != nil {
		return err
	}
	w.log.Info("transmission not said, out of date before the channel was free",
		"flight_id", outcome.FlightID, "role", outcome.Role, "station", transmission.StationID,
		"transmission_id", transmission.ID, "category", transmission.Category,
		"waited", w.config.Now().Sub(waiting.Decided.OccurredAt).Round(time.Second))
	return w.undelivered(ctx, waiting.Decided, outcome, transmission, record, contract.DeliveryStale)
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
// its callsign and the language its pilot chose, where the flight record can
// be read. The menu a controller publishes after this input — the readback
// button among it — is said to that pilot, in that language: built from the
// flight ID alone it named nobody and spoke English ("Toronto Clearance, ,
// request the ANCOL5 departure").
func (w *Worker) flightOf(ctx context.Context, flightID string, channel contract.FrequencyHz) contract.FlightView {
	view := contract.FlightView{ID: flightID, ActiveFrequencyHz: channel}
	if record, found, err := w.flights.Get(ctx, flightID); err == nil && found {
		view.Callsign, view.Language = record.Callsign, record.Language
	}
	return view
}
