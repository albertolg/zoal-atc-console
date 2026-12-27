package tower

import (
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	// cancellationSayable is how long a cancellation can wait for its channel and
	// still be said (Transmission.StaleAt). After it the next one is, in its place in
	// line, so there is never more than one of them waiting.
	cancellationSayable = 4 * time.Minute
	// lateResult is how long after the last moment something can be said its result
	// may still come. In two recorded flights the slowest of 13,600 took 258 seconds
	// from the channel being free, and 22 took more than 120.
	lateResult = 2 * time.Minute
)

// Cancellation is a clearance onto a runway taken back out loud, and what is known
// of the pilot having heard that. It is said again when it did not play, or when
// nothing has come back about it for long enough. Having heard any one of them, the
// pilot has heard it.
type Cancellation struct {
	// ID is the transmission that said so last, empty while the aircraft is not on
	// this frequency to be told.
	ID string `json:"id,omitempty"`
	// Phrase is what has to be read back.
	contract.Phrase
	// Awaiting is the last transmissions that said so and have no result yet
	// (transmissionsRemembered).
	Awaiting []string `json:"awaiting,omitempty"`
	// OwedSince is when it was first said: the place in line of one said again.
	OwedSince time.Time `json:"owedSince,omitzero"`
	// SayAgainAt is when it is said again if nothing reports it played.
	SayAgainAt time.Time `json:"sayAgainAt,omitzero"`
	// Failed is the cockpit reporting it did not play, or nobody there to tell.
	Failed   bool `json:"failed,omitempty"`
	Heard    bool `json:"heard,omitempty"`
	ReadBack bool `json:"readBack,omitempty"`
}

// saidIn records it said in this transmission, or still to be said to an aircraft
// that is not on this frequency.
func (c *Cancellation) saidIn(input contract.Input, words contract.Words) {
	c.Phrase = contract.PhraseOf(words)
	c.SayAgainAt = input.Since().Add(cancellationSayable + lateResult)
	c.Failed, c.Heard, c.ReadBack = false, false, false
	if !input.OnFrequency() {
		c.ID, c.Failed = "", true
		return
	}
	c.ID = input.TransmissionID()
	c.Awaiting = lastOf(append(slices.Clone(c.Awaiting), c.ID), transmissionsRemembered)
	if c.OwedSince.IsZero() {
		c.OwedSince = input.Since()
	}
}

// limited marks how long the transmission of it can wait, and since when it is owed.
func (c *Cancellation) limited(input contract.Input, outcome contract.Outcome) contract.Outcome {
	if outcome.Transmission != nil {
		outcome.Transmission.StaleAt = input.Since().Add(cancellationSayable)
		outcome.Transmission.OwedSince = c.OwedSince
	}
	return outcome
}

// saidBy reports whether a transmission was one that said it.
func (c *Cancellation) saidBy(id string) bool {
	return id != "" && (c.ID == id || slices.Contains(c.Awaiting, id))
}

// result is what became of one of the transmissions that said it. One that did not
// play says nothing about the others.
func (c *Cancellation) result(id string, played bool) {
	c.Awaiting = without(c.Awaiting, id)
	if played {
		c.Heard, c.Failed = true, false
		return
	}
	c.Failed = !c.Heard && len(c.Awaiting) == 0
}

// due reports a pilot who is to be told again.
func (c *Cancellation) due(at time.Time) bool {
	return !c.Heard && (c.Failed || !at.Before(c.SayAgainAt))
}

// without is the transmissions but for one.
func without(ids []string, id string) []string {
	return slices.DeleteFunc(slices.Clone(ids), func(other string) bool { return other == id })
}
