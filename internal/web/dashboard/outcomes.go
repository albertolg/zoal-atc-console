package dashboard

import (
	"context"
	"encoding/json"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Tails reads the newest entries of a stream without consuming them.
type Tails interface {
	Tail(ctx context.Context, stream string, count int64) ([]event.Delivery, error)
}

// outcomesScanned is how far back each role's outcome stream is read.
const outcomesScanned int64 = 3000

// committed is one controller decision, and when it was made.
type committed struct {
	at      time.Time
	outcome atcruntime.OutcomeEvent
}

// outcomes is what a role has committed lately, for every flight, in the order
// it was written. One that cannot be read is left out: the dashboard draws
// what it understands.
func (d *Dashboard) outcomes(ctx context.Context, role contract.Role) ([]committed, error) {
	deliveries, err := d.config.Tails.Tail(ctx, atcruntime.ControllerOutcomeStream(role), outcomesScanned)
	if err != nil {
		return nil, err
	}
	out := make([]committed, 0, len(deliveries))
	for _, delivery := range deliveries {
		var outcome atcruntime.OutcomeEvent
		if json.Unmarshal(delivery.Event.Payload, &outcome) != nil {
			continue
		}
		out = append(out, committed{at: delivery.Event.OccurredAt, outcome: outcome})
	}
	return out, nil
}
