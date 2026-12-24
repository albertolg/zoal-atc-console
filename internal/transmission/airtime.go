package transmission

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// DefaultAirtime is how long one console holds a station's microphone before
// the claim lapses.
//
// It is a lease rather than a flag for the reason every other shared thing here
// is: a console killed holding a station would otherwise silence that frequency
// permanently. Short, because the only thing it protects is the gap between
// deciding to say something and having said it.
const DefaultAirtime = 15 * time.Second

// Duty is where a transmission goes in the queue for its station.
//
// Priority is by duty rather than by arrival. A safety alert for one aircraft
// that has queued behind an ordinary taxi instruction for another is a console
// that got the order of its own responsibilities wrong, and the frequency is
// the one place that ordering is visible.
type Duty int

const (
	// DutyImmediate is a safety alert or an emergency. FAA JO 7110.65 2-1-2
	// makes these first duty priority; everything else on the frequency waits.
	DutyImmediate Duty = 0
	// DutyRoutine is everything else to a real pilot, in the order the pilots
	// called.
	DutyRoutine Duty = 1
	// DutySimulated is a routine transmission to an aircraft the console
	// flies. Into Chicago on 28 November Approach's "make left three-sixty"
	// for ACA252 waited 56 seconds behind the AI traffic on the channel, and
	// was flown from where the aircraft was by then, through the final
	// (#1211). Nobody in an AI cockpit is waiting to hear anything; the person
	// on the frequency is.
	DutySimulated Duty = 2
	// DutySimulatedAdvisory is traffic and the like called to an aircraft the
	// console flies: after everything an aircraft has to act on. Into
	// Washington on 13 December thirty traffic calls and thirty alerts were
	// said on one channel in twenty-five minutes, and the turns onto final
	// waited behind them for up to six (Approach A86).
	DutySimulatedAdvisory Duty = 3
)

// DutyOf is how urgent a transmission's category makes it.
func DutyOf(category contract.TransmissionCategory) Duty {
	switch category {
	case contract.CategorySafetyAlert, contract.CategoryEmergencyAssistance:
		return DutyImmediate
	default:
		return DutyRoutine
	}
}

// DutyFor is where a transmission to a flight goes in line: its category's
// duty, and a routine one to an aircraft the console flies after every routine
// one to a real pilot.
func DutyFor(category contract.TransmissionCategory, flightID string) Duty {
	duty := DutyOf(category)
	if duty == DutyRoutine && flight.Simulated(flightID) {
		return DutySimulated
	}
	return duty
}

// Waiting is one committed transmission in line for its station's frequency.
//
// It carries the whole decided envelope because the outcome stream is
// acknowledged once the transmission is in line: from that point the queue is
// where the work lives, and a console that dies mid-drain must leave enough
// behind for another one to finish saying it.
type Waiting struct {
	// ID is the decided outcome's envelope ID, so the same outcome arriving
	// twice queues one transmission rather than two.
	ID      string `json:"id"`
	Station string `json:"station"`
	Duty    Duty   `json:"duty"`
	// QueuedAt orders one duty against itself. It is the moment the thing that
	// prompted this transmission happened — for a reply, when the pilot keyed
	// up — rather than when it reached this worker, so a turn held up behind a
	// slow model call does not lose its place to one that came after it.
	QueuedAt time.Time      `json:"queued_at"`
	Decided  event.Envelope `json:"decided"`
	// Timing travels with the transmission while it waits, so the wait is
	// one of the hops its acknowledgement reports rather than a gap in them.
	Timing Timing `json:"timing,omitzero"`
}

func (w *Waiting) Validate() error {
	if strings.TrimSpace(w.ID) == "" {
		return fmt.Errorf("transmission: a queued transmission needs an id")
	}
	if strings.TrimSpace(w.Station) == "" {
		return fmt.Errorf("transmission: a queued transmission needs a station")
	}
	if w.QueuedAt.IsZero() {
		return fmt.Errorf("transmission: a queued transmission needs a time")
	}
	return nil
}

// Airtime is one station's frequency: who is speaking on it, and what is
// waiting to be said.
//
// It exists because two individually correct replies are still two people
// talking at once. Every cross-flight decision a controller makes already has
// its own fenced authority — the runway, the beacon pool, surface conflict
// zones — and what is left once those are answered is the channel itself.
//
// It is not simulated airtime. Nothing here models how long a transmission
// takes to say: it orders them and lets one finish before the next begins,
// which is what this console can honestly claim.
type Airtime interface {
	// Wait puts one transmission in line. It is idempotent by ID, so an outcome
	// redelivered by the stream does not queue the same words twice.
	Wait(ctx context.Context, waiting Waiting) error
	// Claim takes the station's microphone for lease, and reports whether this
	// console has it. The holder may retake its own.
	Claim(ctx context.Context, station, consumer string, lease time.Duration) (bool, error)
	// Next is what to say now: the highest duty waiting, earliest first within
	// it. Only the console holding the station may ask.
	Next(ctx context.Context, station, consumer string) (Waiting, bool, error)
	// Spoken takes one transmission out of the line, once it has been said or
	// established that nobody is there to hear it.
	Spoken(ctx context.Context, station, consumer, id string) error
	// Yield gives the microphone back. Only the holder may.
	Yield(ctx context.Context, station, consumer string) error
}

// Lined is an arbiter that can say which stations have transmissions waiting,
// whoever put them in line.
type Lined interface {
	Lined(ctx context.Context) ([]string, error)
}

// waitingFor is the queue entry for one committed outcome. The caller has
// already established that the outcome carries a transmission.
func waitingFor(decided event.Envelope, outcome atcruntime.OutcomeEvent, at time.Time, timing Timing) Waiting {
	transmission := *outcome.Outcome.Transmission
	duty := DutyFor(transmission.Category, outcome.FlightID)
	if duty == DutySimulated && transmission.Category == contract.CategoryAdvisory && !transmission.StaleAt.IsZero() {
		// Said of the picture rather than in answer to a call: an AI pilot
		// waiting on "stand by" is still waiting on it.
		duty = DutySimulatedAdvisory
	}
	if owed := transmission.OwedSince; !owed.IsZero() && owed.Before(at) {
		at = owed
	}
	return Waiting{
		ID:       decided.ID,
		Station:  transmission.StationID,
		Duty:     duty,
		QueuedAt: at,
		Decided:  decided,
		Timing:   timing,
	}
}
