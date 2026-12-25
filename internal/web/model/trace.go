package model

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// One pilot's turn crosses many streams, and possibly as many processes: it is
// transcribed, routed, judged, committed, transmitted and acknowledged. The
// turn's ID is stamped on the first event as its correlation ID and copied by
// every hop below it, so one identifier finds the whole chain.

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
	// Hops is [], not null, for a turn the journal no longer holds.
	Hops []Hop `json:"hops"`
	// Elapsed is how long the turn took from its first hop to its last,
	// which is the usual question.
	Elapsed string `json:"elapsed"`
}

// Trace reconstructs one turn from the diagnostic journal, scanning up to scan
// entries of it (zero for the journal's own default).
//
// It reads the journal, without a consumer group, because following a turn must
// never take work away from a worker.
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
			// Relative to the first hop, to show where the time went.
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
