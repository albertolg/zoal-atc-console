package ground_test

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A flight keeps one ID for its whole journey, so the state records which
// airport it is about. The same aircraft on this position's frequency at
// another field starts afresh.
func TestAnotherAirportsPositionStartsFromNothing(t *testing.T) {
	h := complexGround(t, judging("radio_check", 0.95, nil))
	scenario.AssertStartsAfreshElsewhere(t, h, "FAA-COMPLEX")
}

// Position reports are filed under the nearest airport. An aircraft passing
// another field, not on this position's frequency there, is not being worked by
// it, so nothing is forgotten.
func TestPassingAnotherAirportForgetsNothing(t *testing.T) {
	h := complexGround(t, judging("radio_check", 0.95, nil))
	scenario.AssertKeptWhilePassing(t, h, "FAA-COMPLEX")
}
