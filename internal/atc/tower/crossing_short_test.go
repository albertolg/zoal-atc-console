package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const cancelCrossing34R = "TEST123, cancel crossing clearance, hold position, hold short of runway three four right."

// wentAndStopped is SWA1795 cleared across 34R, and then stopped here with UAL405 at the line.
func wentAndStopped(t *testing.T, here contract.AircraftState) *scenario.Harness {
	t.Helper()
	h, said := crossing34ROn(t, eastOf34R(), seenFrom(swa1795))
	require.Contains(t, said.Text, "cross runway three four right")
	delivered(t, h, said.ID, true)
	h.World(seenFrom(moving(here, 8), ual405))
	require.Nil(t, reportAfter(t, h, 15*time.Second).Transmission)
	h.World(seenFrom(here, ual405))
	require.Nil(t, reportAfter(t, h, 5*time.Second).Transmission)
	return h
}

// SWA1795 stopped 72 metres short of the line and had the runway for two hours. UAL405, in its
// way, was waiting for that runway.
func TestACrossingStoppedShortOfItsLineGivesTheRunwayBack(t *testing.T) {
	stopped := facingAt(39.860324, -104.684268, 268)
	h := wentAndStopped(t, stopped)
	silentFor(t, h, 30*time.Second)
	assert.NotEmpty(t, towerState(t, h).HoldsPavement, "it may only be waiting a moment")

	cancelled := hears(t, h, 30*time.Second, cancelCrossing34R)
	assert.NotEmpty(t, towerState(t, h).HoldsPavement, "until the pilot has heard that")
	delivered(t, h, cancelled.ID, true)
	silentFor(t, h, 30*time.Second)
	assert.Empty(t, towerState(t, h).HoldsPavement)

	silentFor(t, h, 5*time.Minute)
	assert.Empty(t, towerState(t, h).HoldsPavement, "not cleared again with the other in its way")
	again := reportAfter(t, h.World(seenFrom(stopped)), 30*time.Second)
	require.NotNil(t, again.Transmission, "cleared again without calling")
	assert.Contains(t, again.Transmission.Text, "cross runway three four right")
}

// One stopped past the line, or with its nose over it, keeps the runway.
func TestACrossingStoppedAtOrPastItsLineKeepsTheRunway(t *testing.T) {
	for name, here := range map[string]contract.AircraftState{
		"past it": facingAt(39.860330, -104.685600, 268), "nose over it": facingAt(39.860321, -104.684990, 268),
	} {
		t.Run(name, func(t *testing.T) {
			h := wentAndStopped(t, here)
			silentFor(t, h, 10*time.Minute)
			assert.NotEmpty(t, towerState(t, h).HoldsPavement)
		})
	}
}
