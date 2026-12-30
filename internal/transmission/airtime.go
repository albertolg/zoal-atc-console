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
// It is a lease rather than a flag because a console killed holding a station
// would otherwise silence that frequency permanently. It is short because it
// protects only the gap between deciding to say something and having said it.
const DefaultAirtime = 15 * time.Second

// Duty is where a transmission goes in the queue for its station.
//
// Priority is by duty rather than by arrival, so a safety alert for one
// aircraft never waits behind an ordinary instruction for another.
type Duty int

const (
	// DutyImmediate is a safety alert or an emergency. FAA JO 7110.65 2-1-2
	// makes these first duty priority; everything else on the frequency waits.
	DutyImmediate Duty = 0
	// DutyRoutine is everything else to a real pilot, in the order the pilots
	// called.
	DutyRoutine Duty = 1
	// DutySimulated is a routine transmission to an aircraft the console flies.
	// It ranks behind the real pilots because a late instruction is flown from
	// where the aircraft has got to by then, and nobody in an AI cockpit is
	// waiting to hear anything.
	DutySimulated Duty = 2
	// DutySimulatedAdvisory is traffic and the like called to an aircraft the
	// console flies: after everything an aircraft has to act on, so advisories
	// cannot hold up instructions on a busy channel.
	DutySimulatedAdvisory Duty = 3
	// DutySeparation is an ordinary instruction that keeps an aircraft apart
	// from other traffic (contract.Transmission.Separates), whoever is flying
	// it. It ranks after DutyImmediate and ahead of the rest, and waits for a
	// clear channel. The number is out of order because recorded flights and
	// older consoles read the others.
	DutySeparation Duty = 4
)

// MostSeparationsRunning is how many separation instructions a station says in
// a row while a routine call waits. The routine call is then next, so however
// many of them there are, clearances and handoffs are still said.
const MostSeparationsRunning = 4

// runwayLead is how much longer an instruction an empty runway waits for
// (contract.Transmission.RunwayWaits) counts as having waited. It goes ahead of the
// ordinary calls to the console's own aircraft that came up to this long before it,
// and never of an older one, so none waits for ever. Real pilots are answered in the
// order they called, so it does nothing among them.
const runwayLead = 2 * time.Minute

// ahead reports a duty that has the channel held for it while it waits, and is
// not itself held up by a channel held that way (frequency.NextUpHolder).
func (d Duty) ahead() bool { return d == DutyRoutine || d == DutySeparation }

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
	// prompted this transmission happened (for a reply, when the pilot keyed
	// up) rather than when it reached this worker, so a turn held up behind a
	// slow model call does not lose its place to one that came after it.
	QueuedAt time.Time `json:"queued_at"`
	// Leads is one put ahead of calls that came before it, for an empty runway. What
	// its own aircraft was owed before goes up the line with it.
	Leads   bool           `json:"leads,omitempty"`
	Decided event.Envelope `json:"decided"`
	// Settled is what has already been settled about it (Airtime.Settle), nil
	// for nothing: read with it, and never part of what is put in line.
	Settled *Settlement `json:"-"`
	// Timing travels with the transmission while it waits, so its
	// acknowledgement can report the wait as one of the hops.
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

// Fate is what becomes of a transmission in line.
type Fate string

const (
	// FateSaid is one its aircraft is sent.
	FateSaid Fate = "said"
	// FateUnsaid is one its role is told went unsaid.
	FateUnsaid Fate = "unsaid"
)

// Settlement is what becomes of a transmission, with the event that makes it
// so: the words for its aircraft's stream, or the report for its role's. It is
// kept with the transmission, so a console that finds it settled and still in
// line publishes this very event rather than deciding again.
type Settlement struct {
	Fate     Fate           `json:"fate"`
	Stream   string         `json:"stream"`
	Envelope event.Envelope `json:"envelope"`
	// At is when it was settled, by the store's clock.
	At time.Time `json:"-"`
}

// Airtime is one station's frequency: who is speaking on it, and what is
// waiting to be said.
//
// Each controller's cross-flight decisions have their own fenced authority: the
// runway, the beacon pool, surface conflict zones. This one is for the channel
// itself, so that two individually correct replies are not said at once.
//
// It orders transmissions and lets one be sent before the next. It does not
// model how long one takes to say; frequency.Occupancy does.
type Airtime interface {
	// Wait puts one transmission in line. It is idempotent by ID, so an outcome
	// redelivered by the stream does not queue the same words twice.
	//
	// A DutySeparation one takes what was already waiting for its aircraft up
	// the line with it, to be said just before it. Left behind, an older level
	// would be the last thing the pilot heard.
	Wait(ctx context.Context, waiting Waiting) error
	// Claim takes the station's microphone for lease, and reports whether this
	// console has it. The holder may retake its own.
	Claim(ctx context.Context, station, consumer string, lease time.Duration) (bool, error)
	// Next is what to say now: the highest duty waiting, earliest first within
	// it, and a routine call after MostSeparationsRunning. Its Duty is the one
	// it is said with. Only the console holding the station may ask.
	Next(ctx context.Context, station, consumer string) (Waiting, bool, error)
	// Separations is every instruction for separation in line, wherever it
	// stands, so one out of date goes back to its role at once. Nothing else is
	// looked at before its turn: routine transmissions are dropped only when
	// they are reached, and in order, which a role may rely on to learn that
	// the line has got that far. Only the console holding the station may ask.
	Separations(ctx context.Context, station, consumer string) ([]Waiting, error)
	// InLineFor is everything in line for one flight, in order, so what an alert to
	// it overrules is never said after the alert. Only the console holding the
	// station may ask.
	InLineFor(ctx context.Context, station, consumer, flightID string) ([]Waiting, error)
	// Settle records what becomes of a transmission in line, and is false where
	// that has been settled already or this console no longer holds the
	// station. The first settlement stands, so a transmission is never both
	// said and reported unsaid, whichever console stops where.
	Settle(ctx context.Context, station, consumer, id string, settlement Settlement) (Settlement, bool, error)
	// Publish publishes what was settled, and may be asked again by a console
	// that cannot tell whether it was. Words are put on their aircraft's stream
	// once however often it is asked, because nothing between there and the
	// pilot's ear would notice a second; it is false where they were there. A
	// report may be there twice, and its role reads it once, by its ID.
	Publish(ctx context.Context, settlement Settlement) (bool, error)
	// Spoken takes one transmission out of the line, once it is settled or can
	// never be.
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
		// Said of the picture rather than in answer to a call. An answer, even
		// "stand by", is something the AI pilot is waiting on.
		duty = DutySimulatedAdvisory
	}
	if transmission.Separates && duty != DutyImmediate {
		duty = DutySeparation
	}
	if owed := transmission.OwedSince; !owed.IsZero() && owed.Before(at) {
		at = owed
	}
	leads := transmission.RunwayWaits && duty == DutySimulated
	if leads {
		at = at.Add(-runwayLead)
	}
	return Waiting{
		ID:       decided.ID,
		Station:  transmission.StationID,
		Duty:     duty,
		QueuedAt: at,
		Leads:    leads,
		Decided:  decided,
		Timing:   timing,
	}
}
