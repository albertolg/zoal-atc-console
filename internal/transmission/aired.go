package transmission

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// AiredStream is every controller transmission at the moment it went on the
// air: the decided outcome again, stamped when it was sent rather than when it
// was decided.
//
// A transmission waits in line for its channel (airtime.go), so on a busy
// frequency the two moments can be minutes apart. The record of what was said
// follows this stream, so a pilot's HUD does not show words the radio has yet
// to say.
const AiredStream = "transmission-aired"

// aired says that decided has just gone on the air.
func (w *Worker) aired(ctx context.Context, decided event.Envelope, now time.Time) error {
	said := decided
	// A stable ID: a send retried after a failure here is the same airing.
	said.ID = decided.ID + ":aired"
	said.OccurredAt = now
	said.Trace(decided)
	_, err := w.stream.Publish(ctx, AiredStream, said)
	return err
}
