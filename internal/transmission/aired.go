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
// The two moments are minutes apart on a busy frequency. A transmission waits
// in line for its channel (airtime.go), and at Denver Ground with the morning
// bank taxiing that wait was 50 to 190 seconds. The record of what was said
// followed the decisions, so a pilot's HUD showed the words of a transmission
// still in line while the radio was saying one from three minutes before. The
// record is of what was said, so it follows this.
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
