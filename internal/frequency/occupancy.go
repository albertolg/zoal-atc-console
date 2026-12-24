package frequency

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Gap is the quiet after one voice before the next begins
// (docs/architecture/traffic.md, "The frequency"): a pilot waits for it, so a
// reply never steps on the end of the call it answers.
const Gap = time.Second

// ControllerHolder names a position as who is on the channel. One holder holds
// one claim at a time; a later Occupy by the same holder replaces its earlier
// one.
func ControllerHolder(station string) string { return "controller:" + station }

// PilotHolder names an aircraft as who is on the channel, on the same terms.
func PilotHolder(flightID string) string { return "pilot:" + flightID }

// ReadbackHolder holds a channel for the aircraft an instruction was for, for
// ReadbackWindow after it has heard it (#1143). On a real frequency nobody
// keys up between an instruction and its readback: the next voice is the
// addressee's, and the controller is listening for it. The addressee's own
// call is not held up by it, and keying up ends it.
func ReadbackHolder(flightID string) string { return "readback:" + flightID }

// NextUpHolder holds a channel for a controller's instruction to a real pilot
// that is waiting for it to go quiet (#1211). An instruction to a real pilot
// excepts AnyNextUp, so two positions sharing one channel never each wait on
// the other's. It is the station's, because two fields out of range of each
// other may each be holding the same channel (#1384). An AI pilot about to call, and a controller's routine transmission
// to an AI aircraft, wait behind it; the instruction it holds the channel for
// does not, and neither does any other instruction to a real pilot.
func NextUpHolder(station string) string { return AnyNextUp + station }

// AnyNextUp is every station's NextUpHolder, given to QuietFrom as an
// exception.
const AnyNextUp = "nextup:"

// Excepted reports whether QuietFrom leaves a holder out: it is named in
// except, or is of a kind named there.
func Excepted(holder string, except []string) bool {
	for _, name := range except {
		if holder == name || name == AnyNextUp && strings.HasPrefix(holder, name) {
			return true
		}
	}
	return false
}

// NextUpWindow is how long one look at a busy channel holds it for the
// instruction waiting there. It is renewed every time the queue looks again,
// so it lasts as long as the instruction waits and lapses within seconds of a
// console that stops looking.
const NextUpWindow = 3 * time.Second

// ReadbackWindow is how long a channel is left to the aircraft that has just
// heard an instruction to read back: the longest an AI pilot takes to answer
// (aipilot.ReactionMax, 4 s), the gap after a voice, and a second more. A real
// pilot who takes longer is reminded by the controller, as on a real
// frequency.
const ReadbackWindow = 6 * time.Second

// Occupancy is when a channel is in use: one voice at a time, a controller's
// reply, an AI pilot's call or a real pilot's push-to-talk. It decides nothing
// and gates no controller; an AI pilot reads it before it presses.
type Occupancy interface {
	// Occupy says holder is transmitting on channel at site until `until`.
	Occupy(ctx context.Context, channel contract.FrequencyHz, site Site, holder string, until time.Time) error
	// Release says holder has stopped, before the time it claimed.
	Release(ctx context.Context, channel contract.FrequencyHz, holder string) error
	// QuietFrom is the first moment at or after now that nobody in range of
	// site (Site.Reaches) holds the channel and Gap has passed since the last claim ended: now itself when
	// no claim ends after now - Gap. The holders in except are not counted:
	// an aircraft is never held up by the readback window kept for it.
	QuietFrom(ctx context.Context, channel contract.FrequencyHz, site Site, now time.Time, except ...string) (time.Time, error)
}
