package departure_test

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A flight keeps one ID for its whole journey, so this position at the field
// it left and at the field it lands at shared one record. Flown CYOW to CYYZ,
// Toronto Tower told the arrival on final to contact Ottawa's Departure, and
// Ground at Toronto still held Ottawa's taxi. The record says which airport it
// is about, and the same aircraft on this position's frequency at another
// field starts from nothing.
func TestAnotherAirportsPositionStartsFromNothing(t *testing.T) {
	h := working(t, departure.Dependencies{Model: judging("radio_check", 0.95, nil)})
	scenario.AssertStartsAfreshElsewhere(t, h, "CYOW")
}

// Position reports are filed under whichever airport is nearest. An aircraft
// passing another field, not on this position's frequency there, is not being
// worked by it, and nothing is forgotten.
func TestPassingAnotherAirportForgetsNothing(t *testing.T) {
	h := working(t, departure.Dependencies{Model: judging("radio_check", 0.95, nil)})
	scenario.AssertKeptWhilePassing(t, h, "CYOW")
}
