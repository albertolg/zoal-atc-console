package contract

import (
	"context"
	"time"
)

// Exchange is one turn of the conversation a flight has had with this
// console: what the pilot said and what was said back, by whichever position
// answered it.
//
// It is the record as text and nothing else. A role reading it learns what was
// said on the radio, which the pilot also heard; it learns nothing another
// controller decided, refused or reminded anybody about, because that stays in
// that controller's private state.
type Exchange struct {
	// TurnID is the pilot's turn the exchange belongs to, which is how a role
	// leaves out the one it is answering.
	TurnID string `json:"turn_id,omitempty"`
	// Pilot is what the pilot said, empty for a transmission nobody asked for
	// — a handoff on a timer, a reminder.
	Pilot string `json:"pilot,omitempty"`
	// Controller is what was said back, in order, joined.
	Controller string `json:"controller,omitempty"`
	// Spoken is Controller as the pilot heard it, where that was another
	// language, and Language is which. Controller stays English, because it
	// is what a model reads; Spoken is what "say again" repeats.
	Spoken   string   `json:"spoken,omitempty"`
	Language Language `json:"language,omitempty"`
	// By is the role that said it.
	By Role      `json:"by,omitempty"`
	At time.Time `json:"at"`
}

// Exchanges is the recent conversation of one flight, oldest first, across
// every position it has talked to: how the pilot got here is usually on a
// frequency they have left.
type Exchanges interface {
	Recent(ctx context.Context, flightID string, count int) ([]Exchange, error)
}

// ExchangesFunc adapts a function to the port.
type ExchangesFunc func(ctx context.Context, flightID string, count int) ([]Exchange, error)

func (f ExchangesFunc) Recent(ctx context.Context, flightID string, count int) ([]Exchange, error) {
	return f(ctx, flightID, count)
}
