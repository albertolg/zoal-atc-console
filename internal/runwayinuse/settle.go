package runwayinuse

import (
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A field turns its runways round when the wind has convincingly moved, not on
// every report that leans the other way. Wind near the boundary between two
// flows backs and veers between reports, and following each one would have
// departures and arrivals using opposite ends. The field waits to see the wind
// stay where it went, unless the runway in use has stopped being usable.
const (
	// flowConfirmations is how many observations in a row must favour another
	// configuration before the field turns to it.
	flowConfirmations = 2
	// flowTailwindKts is the tailwind on the runway in use past which the
	// field turns at once: FAA JO 7110.65 3-5-1 lets a calm wind runway be
	// used with up to five knots behind it, and no further.
	flowTailwindKts = 5
)

// Decision is the configuration a field has decided to work, and what it
// is weighing instead. It is recorded, so every console asking about the
// field reads one answer, and it changes only through Settle.
type Decision struct {
	Choice
	// BasedOn is the observation this decision last considered. An
	// observation no newer than it has been weighed already.
	BasedOn time.Time `json:"based_on"`
	// Since is when the field turned to this configuration.
	Since time.Time `json:"since"`
	// Candidate is the configuration the latest observations favour instead,
	// and Confirmed how many in a row have.
	Candidate *Choice `json:"candidate,omitempty"`
	Confirmed int     `json:"confirmed,omitempty"`
	// Pavement is what has been seen on the runways (blocked.go). Settle carries
	// it over unread.
	Pavement Pavement `json:"pavement,omitzero"`
}

// Changeover is the field turning from one configuration to another.
type Changeover struct {
	From, To Choice
	At       time.Time
}

// Settle weighs one observation against the field's decision.
//
// fresh is what the observation alone would choose (Select), and chosen whether
// it chose anything. The answer is the decision to record, whether it needs
// recording at all, and the change, when the field turned.
//
// The first decision is the fresh choice. After it, a choice that agrees clears
// any candidate; one that differs becomes the candidate and is taken once
// flowConfirmations observations in a row have chosen it, or at once when the
// tailwind on the runway in use is over flowTailwindKts or the hours of the flow
// in use are over, because a clock does not swing back as a wind does. An observation that
// chooses nothing leaves the field where it was. A decision for a runway the
// field no longer has is no decision.
func Settle(current Decision, held bool, fresh Choice, chosen bool,
	observation contract.Observation, reported bool, flows []navdata.Flow, runways []contract.Runway) (Decision, bool, *Changeover) {
	ends := endsOf(runways)
	heading, exists := endHeading(ends, current.Ident)
	if !held || !exists {
		if !chosen {
			return Decision{}, false, nil
		}
		return Decision{Choice: fresh, BasedOn: observation.ObservedAt, Since: observation.ObservedAt, Pavement: current.Pavement}, true, nil
	}
	if !reported || !observation.ObservedAt.After(current.BasedOn) {
		return current, false, nil
	}
	next := current
	next.BasedOn = observation.ObservedAt
	if !chosen {
		return next, true, nil
	}
	if sameChoice(fresh, current.Choice) {
		// The wind still favours the runway in use. Keep the components the
		// latest wind gives it, so a log shows the current wind.
		next.Choice = fresh
		next.Candidate, next.Confirmed = nil, 0
		return next, true, nil
	}
	turn := false
	if wind := observation.Wind; wind.Known() {
		if tailwind := -wind.HeadwindOn(heading); tailwind > flowTailwindKts {
			fresh.Reason += fmt.Sprintf(", %.0f knot tailwind on %s", tailwind, current.Ident)
			turn = true
		}
	}
	if !turn && hoursOver(flows, current.Flow, observation.ObservedAt) {
		fresh.Reason += ", the hours of " + current.Flow + " are over"
		turn = true
	}
	if !turn {
		if next.Candidate != nil && sameChoice(*next.Candidate, fresh) {
			next.Confirmed++
		} else {
			next.Confirmed = 1
		}
		candidate := fresh
		next.Candidate = &candidate
		if next.Confirmed < flowConfirmations {
			return next, true, nil
		}
	}
	change := &Changeover{From: current.Choice, To: fresh, At: observation.ObservedAt}
	return Decision{Choice: fresh, BasedOn: observation.ObservedAt, Since: observation.ObservedAt, Pavement: current.Pavement}, true, change
}

// hoursOver reports that the field publishes the named flow, and not for this
// time of day.
func hoursOver(flows []navdata.Flow, name string, at time.Time) bool {
	over := false
	for _, flow := range flows {
		if name == "" || flow.Name != name {
			continue
		}
		if inHours(flow, at) {
			return false
		}
		over = true
	}
	return over
}

// sameChoice is one configuration: the same flow and the same runway end.
func sameChoice(left, right Choice) bool {
	return left.Flow == right.Flow && sameEnd(left.Ident, right.Ident)
}

func endHeading(ends []runwayEnd, ident string) (float64, bool) {
	for _, end := range ends {
		if sameEnd(end.ident, ident) {
			return end.headingDeg, true
		}
	}
	return 0, false
}
