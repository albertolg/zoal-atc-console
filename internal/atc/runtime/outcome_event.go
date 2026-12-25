package runtime

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// OutcomeEvent is the transport payload published after a controller turn is
// durably committed. Its envelope ID is stable across crash recovery.
type OutcomeEvent struct {
	InputEventID string        `json:"input_event_id"`
	Role         contract.Role `json:"role"`
	FlightID     string        `json:"flight_id"`
	StationID    string        `json:"station_id"`
	// Facility is the airport the station works. Activation uses it to know
	// where a role was working an aircraft from once the aircraft has flown
	// elsewhere.
	Facility     string           `json:"facility,omitempty"`
	StateVersion uint64           `json:"state_version"`
	Outcome      contract.Outcome `json:"outcome"`
	// DecidedAt is when the controller decided the outcome, on the deciding
	// console's clock, and does not change when the outcome is published again.
	// It orders what different roles decided about one flight, which state
	// versions cannot because each role counts its own.
	DecidedAt time.Time `json:"decided_at"`
}

// DeadLetter is an input no controller could decide, and why, kept on the
// role's dead-letter stream for an operator to read.
type DeadLetter struct {
	EntryID       string     `json:"entry_id"`
	EventID       string     `json:"event_id,omitempty"`
	EventType     event.Type `json:"event_type,omitempty"`
	SchemaVersion uint16     `json:"schema_version,omitempty"`
	Reason        string     `json:"reason"`
}
