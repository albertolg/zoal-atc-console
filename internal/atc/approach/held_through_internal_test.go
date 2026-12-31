package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ual1349 is UAL1349 at a simulated O'Hare (kord/30, 31 December 2026), on its base to 27R 26
// miles out, with UAL2347 for the same runway at its level, on another position and not cleared.
func ual1349(t *testing.T, own, ual2347 placed, cleared ...contract.LandingPlace) *flownOn {
	a := recordedAt(t, "27R", own, 100*time.Second).with("ual2347", ual2347)
	a.m.inUse = givenRunway{a.input.Flight.ID: "27R", "ual2347": "27R"}
	a.m.landing = &landingOrder{places: cleared}
	a.state.Vectoring.Base = true
	return a
}

// The turn onto final waited for UAL2347, which was then sent out again. UAL1349 crossed its
// final and flew beside UAL1928 on 28C's, 0.3 miles away, for three minutes.
func TestAnArrivalIsNotHeldThroughItsFinalForOneNotCleared(t *testing.T) {
	own, other := placed{42.006913, -87.289071, 4000, 230.6, 191}, placed{42.056609, -87.329871, 4000, 190.3, 191}
	waits := func(a *flownOn) bool { return a.m.turnOnWaits(t.Context(), a.state, a.input, a.finalTo(t, "27R")) }
	assert.False(t, waits(ual1349(t, own, other)))

	assert.True(t, waits(ual1349(t, own, other, clearedLine("ual2347", "27R"))), "one cleared is waited for")

	early := own
	early.latitude, early.longitude = own.latitude+3.0/60, own.longitude+0.03
	assert.True(t, waits(ual1349(t, early, other)), "three miles before the final it can still wait")

	onFinal := placed{41.984, -87.34, 4000, 270, 180}
	onFinal.latitude = 42.0021
	assert.True(t, waits(ual1349(t, own, onFinal)), "one on the final is waited for")

	notBase := ual1349(t, own, other)
	notBase.state.Vectoring.Base = false
	assert.True(t, waits(notBase), "a downwind is not turned in for this")
}
