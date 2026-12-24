package model

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// One pilot's turn is not one message. Keying up produces an audio turn, which
// produces a transcript, which is assigned to a role, which is judged, decided,
// committed, transmitted and acknowledged — eight streams and, in a split
// deployment, as many processes. Each hop already records the message that
// caused it; what an operator following a complaint needs is the whole chain
// under one identifier.
//
// That identifier is the turn the pilot spoke. It is stamped where the audio
// turn is published and copied by every hop below it, so "what happened to the
// call at 14:32" is a question with an answer rather than a grep across six
// logs on four machines.

// Hop is one journalled event in a turn, as an operator reads it: what
// happened, where, when, and what it happened because of.
type Hop struct {
	Stream      string          `json:"stream"`
	EntryID     string          `json:"entry_id"`
	EventID     string          `json:"event_id"`
	Type        event.Type      `json:"type"`
	OccurredAt  time.Time       `json:"occurred_at"`
	SinceStart  string          `json:"since_start"`
	CausationID string          `json:"causation_id,omitempty"`
	FlightID    string          `json:"flight_id,omitempty"`
	StationID   string          `json:"station_id,omitempty"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

// Trace is one turn, every hop it crossed, oldest first.
type Trace struct {
	ID string `json:"id"`
	// Hops is [], not null, for a turn the journal no longer holds: an empty
	// answer rather than a partial chain presented as a whole one.
	Hops []Hop `json:"hops"`
	// Elapsed is how long the turn took from its first hop to its last,
	// which is the usual question.
	Elapsed string `json:"elapsed"`
}

// Trace reconstructs one turn from the diagnostic journal, scanning up to scan
// entries of it (zero for the journal's own default).
//
// It reads the journal rather than the authoritative streams, and reads it
// without a consumer group, because following a turn must never take work away
// from a worker that is trying to finish it.
func (o *Operator) Trace(ctx context.Context, correlation string, scan int64) (Trace, error) {
	records, err := o.Streams.TraceFlow(ctx, correlation, scan)
	if err != nil {
		return Trace{}, err
	}
	out := Trace{ID: correlation, Hops: make([]Hop, 0, len(records))}
	var start time.Time
	for _, record := range records {
		if start.IsZero() {
			start = record.Event.OccurredAt
		}
		out.Hops = append(out.Hops, Hop{
			Stream: record.Stream, EntryID: record.EntryID, EventID: record.Event.ID,
			Type: record.Event.Type, OccurredAt: record.Event.OccurredAt,
			// Elapsed rather than absolute, because the question about a turn
			// is almost always where the seconds went.
			SinceStart:  record.Event.OccurredAt.Sub(start).Round(time.Millisecond).String(),
			CausationID: record.Event.CausationID, FlightID: record.Event.FlightID,
			StationID: record.Event.StationID, Payload: record.Event.Payload,
		})
	}
	if len(out.Hops) > 0 {
		out.Elapsed = out.Hops[len(out.Hops)-1].SinceStart
	}
	return out, nil
}
