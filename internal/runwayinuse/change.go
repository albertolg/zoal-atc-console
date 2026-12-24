package runwayinuse

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Publisher puts an event on a stream.
type Publisher interface {
	Publish(ctx context.Context, stream string, envelope event.Envelope) (string, error)
}

// ChangedStream carries a field turning round to every controller working an
// aircraft there.
const ChangedStream = "field-runway-changed"

// Change is a field turning from one configuration to another.
type Change struct {
	Airport string    `json:"airport"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	Flow    string    `json:"flow,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	At      time.Time `json:"at"`
}

// ID is the change's own identity: one field turning on one observation is
// one change, whichever console noticed it.
func (c *Change) ID() string {
	return "runway-change:" + strings.ToUpper(c.Airport) + ":" + strconv.FormatInt(c.At.Unix(), 10)
}

// PublishChanges is the Config.Changed a console is given: each change
// published on ChangedStream under its own ID, so two consoles noticing one
// change put one event there.
//
// A change that cannot be published is logged and not retried. The decision
// is already recorded, so every controller still reads the new runway the
// next time it asks, which is its next report; what is lost is only the
// moment's warning.
func PublishChanges(stream Publisher, log *slog.Logger) func(context.Context, Change) {
	if log == nil {
		log = slog.Default()
	}
	return func(ctx context.Context, change Change) {
		log.Info("field turned its runways round", "airport", change.Airport,
			"from", change.From, "to", change.To, "flow", change.Flow, "reason", change.Reason,
			"observed_at", change.At)
		envelope, err := event.New(change.ID(), event.TypeFieldRunwayChanged, change.At, change)
		if err == nil {
			envelope.CorrelationID = envelope.ID
			_, err = stream.Publish(ctx, ChangedStream, envelope)
		}
		if err != nil {
			log.Warn("runway change not published", "airport", change.Airport, "error", err)
		}
	}
}
