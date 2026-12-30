package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// turningOff25 is an arrival of a type leaving 25 at 15 knots, this far beside its
// centreline.
func turningOff25(designator string, side float64) contract.WorldView {
	own := besideRunway25(1200, side)
	own.GroundspeedKts, own.AircraftType = 15, designator
	return contract.WorldView{Ownship: own}
}

// Arrivals at O'Hare and Denver kept the runway until 150 metres from it, seconds longer
// than it took them to be past a hold line at 80 or 90.
func TestAnArrivalPastTheHoldLineGivesTheRunwayBack(t *testing.T) {
	for name, c := range map[string]struct {
		designator  string
		still, gone float64
	}{
		"a 737":          {"B738", 95, 105},
		"a 777":          {"B77W", 112, 120},
		"a type unknown": {"", 140, 151},
	} {
		t.Run(name, func(t *testing.T) {
			h := rollingOutBeside(t, 600, 440, readbackVerdict{})
			reportAfter(t, h.World(rolling(1100, 50)), time.Second)

			still := reportAfter(t, h.World(turningOff25(c.designator, c.still)), 5*time.Second)
			assert.Equal(t, "tower_arrival_still_on_the_runway", still.NoActionReason, "its tail can be over the line at 80 metres")
			assert.NotEmpty(t, towerState(t, h).HoldsPavement)

			reportAfter(t, h.World(turningOff25(c.designator, c.gone)), 2*time.Second)
			assert.Empty(t, towerState(t, h).HoldsPavement, "all of it is past the line")
		})
	}
}

// One that has not read back a hold short of the next runway stays with Tower.
func TestAnArrivalThatOwesAHoldShortIsKeptPastTheHoldLine(t *testing.T) {
	h := rollingOutBeside(t, 220, 60, readbackVerdict{})
	reportAfter(t, h.World(rolling(400, 120)), time.Second)
	said := reportAfter(t, h.World(rolling(900, 50)), 10*time.Second)
	if assert.NotNil(t, said.Transmission) {
		assert.Contains(t, said.Transmission.Text, "hold short of runway two five right")
	}

	reportAfter(t, h.World(turningOff25("B738", 105)), 5*time.Second)
	assert.NotEmpty(t, towerState(t, h).HoldsPavement)
}
