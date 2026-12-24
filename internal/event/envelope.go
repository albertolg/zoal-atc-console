package event

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const SchemaVersionV1 uint16 = 1

// How a schema change reaches a fleet.
//
// Consoles are upgraded one at a time, so for the length of every rollout two
// versions of this code read the same streams. The rule that makes that safe is
// not a version negotiation, it is a constraint on what a change may be:
//
// A change that adds a field keeps the version. Every payload here is decoded
// into a struct that ignores fields it does not know, and no consumer may
// require a field a previous version did not send, so an old console reads a
// new console's message correctly by ignoring the part it has no use for. This
// is the only kind of change that has been needed so far.
//
// A change that removes or repurposes a field is not a version bump either: it
// is a new stream. Old and new consumers would otherwise compete for the same
// entries in one consumer group, and half of a facility's work would be read by
// the half of the fleet that cannot understand it. Two streams let the old one
// drain while the new one fills, and the old one is deleted after the rollout
// rather than during it.
//
// So the version exists to catch the mistake rather than to manage the rollout.
// A message from a version this build does not know is a message it must not
// guess at: it is refused, loudly, naming the reason, because "an instance here
// is older than the fleet" and "this message is corrupt" call for opposite
// responses from an operator.

// SchemaAhead reports whether a version was written by something newer than
// this build.
func SchemaAhead(version uint16) bool { return version > SchemaVersionV1 }

// UnsupportedSchema explains a version this build will not read, in the terms
// an operator has to act in.
func UnsupportedSchema(what string, version uint16) error {
	if SchemaAhead(version) {
		return fmt.Errorf("%s: schema %d was published by a newer console than this one", what, version)
	}
	return fmt.Errorf("%s: schema %d is not a version this console reads", what, version)
}

type Type string

const (
	TypeControllerInput   Type = "controller.input"
	TypeControllerOutcome Type = "controller.outcome"
	TypeTurnCompleted     Type = "stt.completed"
	TypeModelCompleted    Type = "model.completed"
	TypeModelFailed       Type = "model.failed"
	TypeDeadLetter        Type = "system.dead_letter"

	// TypePluginConnected and the types below it are the aircraft leg. Ingress
	// observations are facts about one flight; egress is work addressed to the
	// console instance holding its socket.
	TypePluginConnected    Type = "plugin.connected"
	TypePluginDisconnected Type = "plugin.disconnected"
	TypePluginTelemetry    Type = "plugin.telemetry"
	TypePluginEgress       Type = "plugin.egress"
	TypeDeliveryResult     Type = "delivery.result"
	TypePanelRequest       Type = "plugin.panel_request"
	// TypeFlightSessionEnded is the pilot saying the journey a console has been
	// working is over. A flight ID comes from the plugin installation, so
	// nothing else distinguishes flying again tomorrow from still sitting at
	// the gate.
	TypeFlightSessionEnded Type = "flight.session_ended"

	// TypeWorldTrackChanged is a change to the world picture, never the
	// picture itself: consumers read the canonical projection rather than
	// reassembling one.
	TypeWorldTrackChanged Type = "world.track_changed"
	TypeWeatherReported   Type = "weather.reported"
	// TypeFieldRunwayChanged is a field turning its runways round: the
	// decision recorded once, for every controller working an aircraft there.
	TypeFieldRunwayChanged Type = "field.runway_changed"
	// TypeAircraftReading is the aircraft answering a controller's query for
	// datarefs it does not stream.
	TypeAircraftReading Type = "plugin.aircraft_reading"

	// TypeMenuRequested is the cockpit asking who it is tuned to for the calls
	// it can make by button (docs/architecture/pilot-menu.md).
	// TypeControllerMenu is a position's answer, a projection of its state
	// that commits nothing.
	TypeMenuRequested  Type = "plugin.menu_requested"
	TypeControllerMenu Type = "controller.menu"

	// TypeControllerGuidance is a position's taxi route as lights for the
	// cockpit (#1041): like a menu, a projection that commits nothing.
	TypeControllerGuidance Type = "controller.guidance"

	// TypeTrafficCommand is an instruction to one of the console's AI
	// aircraft (internal/traffic): altitude, heading, speed, direct-to,
	// resume own navigation, release for departure.
	TypeTrafficCommand Type = "traffic.command"
)

// KnownTypes returns the full event vocabulary in display order.
func KnownTypes() []Type {
	return []Type{
		TypeControllerInput,
		TypeControllerOutcome,
		TypeTurnCompleted,
		TypeModelCompleted,
		TypeModelFailed,
		TypeDeadLetter,
		TypePluginConnected,
		TypePluginDisconnected,
		TypePluginTelemetry,
		TypePluginEgress,
		TypeDeliveryResult,
		TypePanelRequest,
		TypeFlightSessionEnded,
		TypeWorldTrackChanged,
		TypeWeatherReported,
		TypeFieldRunwayChanged,
		TypeAircraftReading,
		TypeMenuRequested,
		TypeControllerMenu,
		TypeControllerGuidance,
		TypeTrafficCommand,
	}
}

// Envelope is the stable internal event boundary. Payload schemas are owned by
// the producing capability and selected by Type plus SchemaVersion.
type Envelope struct {
	ID            string          `json:"id"`
	Type          Type            `json:"type"`
	SchemaVersion uint16          `json:"schema_version"`
	OccurredAt    time.Time       `json:"occurred_at"`
	FlightID      string          `json:"flight_id,omitempty"`
	StationID     string          `json:"station_id,omitempty"`
	CorrelationID string          `json:"correlation_id,omitempty"`
	CausationID   string          `json:"causation_id,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

// New marshals a typed payload into a version-one envelope.
func New(id string, eventType Type, occurredAt time.Time, payload any) (Envelope, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("event: encode %s payload: %w", eventType, err)
	}
	envelope := Envelope{
		ID: id, Type: eventType, SchemaVersion: SchemaVersionV1,
		OccurredAt: occurredAt.UTC(), Payload: body,
	}
	if err := envelope.Validate(); err != nil {
		return Envelope{}, err
	}
	return envelope, nil
}

// Read is an envelope's payload as the type its event carries. False when the
// envelope is another event, or its payload does not decode.
func Read[T any](envelope Envelope, eventType Type) (T, bool) {
	var payload T
	if envelope.Type != eventType || json.Unmarshal(envelope.Payload, &payload) != nil {
		return payload, false
	}
	return payload, true
}

// Trace records that this envelope exists because parent arrived.
//
// The two identifiers answer different questions and both are worth keeping.
// Causation is the immediate parent, which is how a worker's output is tied to
// the exact message it was handed. Correlation is whatever started the chain,
// which is copied rather than replaced: a pilot's turn crosses six streams
// between the push-to-talk and the readback, and an operator following it wants
// one identifier for the turn, not six identifiers for the hops.
//
// A parent with no correlation of its own is the start of a chain, so it
// becomes the correlation for everything below it.
func (e *Envelope) Trace(parent Envelope) {
	e.CausationID = parent.ID
	e.CorrelationID = parent.CorrelationID
	if strings.TrimSpace(e.CorrelationID) == "" {
		e.CorrelationID = parent.ID
	}
}

func (e *Envelope) Validate() error {
	if strings.TrimSpace(e.ID) == "" {
		return fmt.Errorf("event: id is required")
	}
	if strings.TrimSpace(string(e.Type)) == "" {
		return fmt.Errorf("event: type is required")
	}
	if e.SchemaVersion == 0 {
		return fmt.Errorf("event: schema version is required")
	}
	if e.OccurredAt.IsZero() {
		return fmt.Errorf("event: occurred_at is required")
	}
	if len(e.Payload) == 0 || !json.Valid(e.Payload) {
		return fmt.Errorf("event: payload must be valid JSON")
	}
	return nil
}
