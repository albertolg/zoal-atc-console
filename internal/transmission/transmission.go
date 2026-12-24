// Package transmission puts an authorized controller transmission on the right
// aircraft's radio.
//
// It is the last gate before a pilot hears anything, and it holds exactly two
// opinions, both about addressability rather than content:
//
//   - The aircraft must still be listening on the station's frequency. A
//     controller decided to speak using the radio captured when the pilot keyed
//     up, and transcription takes time. A pilot who has since changed frequency
//     will not hear the reply, and the console must not believe they did.
//   - The aircraft must still be on the connection the work was decided for.
//     The egress entry carries the ownership epoch, so a reply for a socket that
//     has since dropped is discarded by the gateway rather than read out to a
//     pilot who has re-announced and is somewhere else.
//
// It never chooses or rewrites words. Phraseology is controller policy, and the
// text arrives already authorized.
package transmission

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

const (
	ConsumerGroup    = "transmission-workers"
	DeadLetterStream = "transmission-dead-letter"
)

// Generations allocates the delivery-acknowledgement number an aircraft echoes
// back. It must be unique per aircraft across every console, so it is a shared
// counter rather than anything process-local.
type Generations interface {
	Next(ctx context.Context, flightID string) (uint64, error)
}

// Record remembers which controller a queued transmission came from, so the
// aircraft's acknowledgement can be handed back to them rather than dropped.
type Record struct {
	FlightID       string        `json:"flight_id"`
	Generation     uint64        `json:"generation"`
	TransmissionID string        `json:"transmission_id"`
	Role           contract.Role `json:"role"`
	Station        contract.StationView
	QueuedAt       time.Time `json:"queued_at"`
	// TurnID is the pilot's transmission this one answers, when there was one.
	// It is kept here because the aircraft acknowledges by generation and knows
	// nothing else, so this ledger is the only place that can tie the pilot's
	// acknowledgement back to the turn that started the exchange.
	TurnID string `json:"turn_id,omitempty"`
	// Timing is when the transmission passed each hop before QueuedAt, kept
	// so the acknowledgement can say where the reply's seconds went.
	Timing Timing `json:"timing,omitzero"`
	// Readback is that the transmission asked for a readback on the air:
	// once the aircraft has heard it, the channel is left to it for a
	// moment (frequency.ReadbackHolder, #1143).
	Readback bool `json:"readback,omitempty"`
}

// Ledger holds queued transmissions until the aircraft says what happened to
// them. It is short-lived: an acknowledgement that never comes is answered by a
// timeout, not by keeping the entry forever.
type Ledger interface {
	Queued(ctx context.Context, record Record) error
	Sent(ctx context.Context, flightID string, generation uint64) (Record, bool, error)
}

// speech turns an authorized transmission into the frame the client expects.
//
// Only a safety alert or emergency assistance may interrupt speech already
// playing. Everything else waits its turn, because cutting off a clearance to
// deliver an advisory is worse than the advisory being a second late.
func speech(t contract.Transmission, generation uint64, voice int) *wire.ATCReply {
	reply := &wire.ATCReply{
		Type: wire.TypeATCReply,
		// A datalink transmission is shown, not said: the cockpit puts it
		// up and acknowledges it at once.
		Speak:      !t.Datalink,
		Generation: generation,
		Voice:      voice,
		// The channel it was said on, so the aircraft hears it on the radio
		// tuned there and not merely on its first one.
		FrequencyHz: uint64(t.FrequencyHz),
		// What the pilot hears is the words in their language where the role
		// had them, and the cockpit is told which language, so it reads them
		// with that language's pronunciation.
		Text: t.Said(),
	}
	if language := t.SaidIn(); !language.English() {
		reply.Language = language.Code()
	}
	switch t.Category {
	case contract.CategorySafetyAlert:
		reply.Category = wire.CategorySafetyAlert
	case contract.CategoryEmergencyAssistance:
		reply.Category = wire.CategoryEmergencyAssistance
	}
	return reply
}
