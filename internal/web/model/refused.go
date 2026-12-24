package model

import (
	"context"
	"encoding/json"
	"sort"
	"time"
)

// DefaultDeadLetters and MaxDeadLetters bound how many refusals are read from
// each dead-letter stream.
const (
	DefaultDeadLetters int64 = 20
	MaxDeadLetters     int64 = 200
)

// Refused is one message the console would not process, as an operator reads
// it: which queue it was refused from, when, and why.
type Refused struct {
	Stream      string    `json:"stream"`
	EntryID     string    `json:"entry_id"`
	EventID     string    `json:"event_id,omitempty"`
	OccurredAt  time.Time `json:"occurred_at"`
	CausationID string    `json:"causation_id,omitempty"`
	// The turn this refusal belongs to, which is what the trace takes: the
	// number says something was refused, this says which pilot it happened
	// to.
	CorrelationID string          `json:"correlation_id,omitempty"`
	FlightID      string          `json:"flight_id,omitempty"`
	StationID     string          `json:"station_id,omitempty"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

// DeadLetters is what the console refused, newest first, and which streams
// were read for it.
type DeadLetters struct {
	// Refused is [], not null, when nothing was: a script iterating it should
	// not have to special-case a console that has refused nothing.
	Refused []Refused `json:"refused"`
	Streams []string  `json:"streams"`
}

// DeadLetters reads up to limit refusals from each dead-letter stream.
//
// The metric says how many there are, which is the number to alert on and
// useless for doing anything about it. This is the other half: the payload is
// passed through whole rather than summarised, because the shape of a dead
// letter belongs to whichever worker refused the message and this model has
// no business knowing them all.
func (o *Operator) DeadLetters(ctx context.Context, limit int64) (DeadLetters, error) {
	if limit <= 0 {
		limit = DefaultDeadLetters
	}
	limit = min(limit, MaxDeadLetters)
	out := DeadLetters{Refused: []Refused{}, Streams: DeadLetterStreams()}
	for _, stream := range out.Streams {
		entries, err := o.Streams.Tail(ctx, stream, limit)
		if err != nil {
			return DeadLetters{}, err
		}
		for _, entry := range entries {
			out.Refused = append(out.Refused, Refused{
				Stream: stream, EntryID: entry.EntryID, EventID: entry.Event.ID,
				OccurredAt: entry.Event.OccurredAt, CausationID: entry.Event.CausationID,
				CorrelationID: entry.Event.CorrelationID,
				FlightID:      entry.Event.FlightID, StationID: entry.Event.StationID,
				Payload: entry.Event.Payload,
			})
		}
	}
	sort.Slice(out.Refused, func(i, j int) bool {
		return out.Refused[i].OccurredAt.After(out.Refused[j].OccurredAt)
	})
	return out, nil
}
