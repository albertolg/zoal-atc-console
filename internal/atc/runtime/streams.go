package runtime

import (
	"fmt"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// EventStream is retained as the runtime-facing name of the shared durable
// event port. Controller packages never import it.
type EventStream = event.Stream

// ControllerInputStream is a role's inputs about aircraft the console flies.
// InputStreamFor chooses between it and ControllerPilotStream.
func ControllerInputStream(role contract.Role) string {
	return "controller-input-" + string(role)
}

// ControllerPilotStream is a role's inputs about flights real pilots fly
// (docs/architecture/pilot-priority.md).
//
// A console reads a role's stream in order and holds a bounded number of its
// inputs. With one stream, AI aircraft waiting on a slow model filled that
// claim, and on 6 December a real pilot's "ready for departure" at Bristol was
// decided 588 seconds after it was pressed. On a stream and a claim of their
// own, real pilots wait behind nobody the console flies.
func ControllerPilotStream(role contract.Role) string {
	return ControllerInputStream(role) + "-pilot"
}

// InputStreamFor is the stream a role's input about a flight is published to.
// Every producer asks here: all of a flight's inputs are on one stream, which
// is what keeps them in order.
func InputStreamFor(role contract.Role, flightID string) string {
	if flight.Simulated(flightID) {
		return ControllerInputStream(role)
	}
	return ControllerPilotStream(role)
}

func ControllerOutcomeStream(role contract.Role) string {
	return "controller-outcome-" + string(role)
}

func ControllerDeadLetterStream(role contract.Role) string {
	return "controller-dead-letter-" + string(role)
}

func ControllerConsumerGroup(role contract.Role) string {
	return "controller-workers-" + string(role)
}

// NewControllerInputEnvelope is the producer-side boundary used by routing
// components after they assign one input to one controller role.
func NewControllerInputEnvelope(input contract.Input) (event.Envelope, error) {
	if err := input.Validate(); err != nil {
		return event.Envelope{}, err
	}
	if input.OccurredAt.IsZero() {
		return event.Envelope{}, fmt.Errorf("atc runtime: input occurred_at is required for publication")
	}
	envelope, err := event.New(input.EventID, event.TypeControllerInput, input.OccurredAt, input)
	if err != nil {
		return event.Envelope{}, err
	}
	envelope.FlightID = input.Flight.ID
	envelope.StationID = input.Station.ID
	return envelope, nil
}

func validateControllerInputEnvelope(envelope event.Envelope) error {
	if err := envelope.Validate(); err != nil {
		return err
	}
	if envelope.Type != event.TypeControllerInput {
		return fmt.Errorf("atc runtime: event type is %q, want %q", envelope.Type, event.TypeControllerInput)
	}
	if envelope.SchemaVersion != event.SchemaVersionV1 {
		return event.UnsupportedSchema("atc runtime: controller input", envelope.SchemaVersion)
	}
	return nil
}
