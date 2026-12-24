package transmission

import (
	"time"
)

// Timing is when one transmission passed each hop this worker can see, so
// the question a slow reply raises — where did the seconds go — is answered
// in the log line that says the pilot heard it, rather than by joining six
// streams by hand.
//
// Every hop is read off a clock that hop was written on. Input is the moment
// the thing that prompted the transmission happened, which for a reply is
// the transcript reaching the console; Committed is the controller outcome's
// entry on the store's clock; Read is this worker taking it up. Queued, when
// the frame went onto the flight's egress stream, is the ledger's QueuedAt.
// A zero time is a hop nothing recorded, and its interval is left out rather
// than reported as nothing.
type Timing struct {
	InputAt     time.Time `json:"input_at,omitzero"`
	CommittedAt time.Time `json:"committed_at,omitzero"`
	ReadAt      time.Time `json:"read_at,omitzero"`
}

// hops are the intervals between consecutive stamps, as structured log
// attributes. heard is when the aircraft's acknowledgement reached the
// console, and playback is how long the client says the transmission took to
// say; both are zero until it has been acknowledged.
//
//   - decide_ms: input to commit — the controller's lane, its model calls and
//     its policy. A reply the controller stood the pilot by for is measured
//     from the input that prompted it, never from the pilot's first call.
//   - carry_ms: commit to this worker reading the outcome.
//   - airtime_ms: waiting for the frequency, behind other transmissions.
//   - deliver_ms: egress to the acknowledgement, which the client sends once
//     the audio has played, so it holds synthesis and playback both.
//   - first_word_ms: input to the estimated start of playback, which is what
//     a pilot feels as the controller's reply time. An estimate: the client
//     reports the length of the audio and when it finished, not when it began.
func (t *Timing) hops(queued, heard time.Time, playback time.Duration) []any {
	var attrs []any
	interval := func(name string, from, to time.Time) {
		if from.IsZero() || to.IsZero() || to.Before(from) {
			return
		}
		attrs = append(attrs, name, to.Sub(from).Milliseconds())
	}
	interval("decide_ms", t.InputAt, t.CommittedAt)
	interval("carry_ms", t.CommittedAt, t.ReadAt)
	interval("airtime_ms", t.ReadAt, queued)
	if heard.IsZero() {
		interval("since_input_ms", t.InputAt, queued)
		return attrs
	}
	interval("deliver_ms", queued, heard)
	if playback > 0 {
		attrs = append(attrs, "playback_ms", playback.Milliseconds())
		interval("first_word_ms", t.InputAt, heard.Add(-playback))
	}
	interval("total_ms", t.InputAt, heard)
	return attrs
}
