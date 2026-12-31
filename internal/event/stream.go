package event

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Stream is the transport-neutral durable delivery port used by independently
// scalable workers. The Redis adapter provides the production implementation.
type Stream interface {
	EnsureGroup(context.Context, string, string) error
	Publish(context.Context, string, Envelope) (string, error)
	ReadNew(context.Context, string, string, string, int64, time.Duration) ([]Delivery, error)
	ClaimStale(context.Context, string, string, string, time.Duration, int64) ([]Delivery, error)
	Ack(context.Context, string, string, ...string) error
}

// Addressed is an envelope and the stream it is for, where several are
// published together.
type Addressed struct {
	Stream string
	Event  Envelope
}

// Delivery identifies one transport entry carrying an envelope. An entry whose
// envelope could not be read is delivered with an empty one, of no type a
// worker takes, so it is set aside like any message its reader cannot use.
type Delivery struct {
	EntryID string
	Event   Envelope
}

// WrittenAt is when the entry was appended to its stream, read off an entry ID
// the store assigned as "<unix milliseconds>-<sequence>".
//
// An envelope's OccurredAt is copied down a turn from what started it, so it
// says when the pilot spoke rather than when this hop happened. The entry ID is
// the only record of the hop, and is on the store's one clock. False when the
// ID carries no plausible time, such as "1-0".
func (d *Delivery) WrittenAt() (time.Time, bool) {
	stamp, _, found := strings.Cut(d.EntryID, "-")
	if !found {
		return time.Time{}, false
	}
	millis, err := strconv.ParseInt(stamp, 10, 64)
	// Before 2020 is not a time this console wrote anything.
	if err != nil || millis < 1577836800000 {
		return time.Time{}, false
	}
	return time.UnixMilli(millis).UTC(), true
}

// FlowRecord is one diagnostic observation of an envelope being published to
// a logical stream. It is read-only telemetry, never an authoritative work
// queue.
type FlowRecord struct {
	EntryID string   `json:"entry_id"`
	Stream  string   `json:"stream"`
	Event   Envelope `json:"event"`
}

// FlowSource exposes the shared diagnostic event journal to dashboards and
// operational tooling without giving them consumer-group authority.
type FlowSource interface {
	RecentFlow(context.Context, int64) ([]FlowRecord, error)
	ReadFlow(context.Context, string, int64, time.Duration) ([]FlowRecord, error)
}
