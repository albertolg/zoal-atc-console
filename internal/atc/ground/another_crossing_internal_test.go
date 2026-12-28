package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Tower keeps a crossing aircraft to depart only where no other runway is on its way,
// and only Ground knows the way. SKW5402 at Milwaukee had 25R after 31.
func TestTowerIsToldWhetherAnotherCrossingFollows(t *testing.T) {
	taxi := TaxiInstruction{
		Destination: "19R", DestinationRunway: true, Intersection: "V",
		HoldShort: "31", HoldLine: "a", Later: []HoldPoint{{Runway: "25R", Line: "b"}},
	}
	said := func(taxi TaxiInstruction, runway string) bool {
		beyond := beyondTheRunway(nil, taxi, runway, handoffForCrossing)
		require.NotNil(t, beyond.anotherCrossing)
		assert.Equal(t, "19R", beyond.destination)
		assert.Equal(t, "V", beyond.intersection)
		return *beyond.anotherCrossing
	}
	assert.True(t, said(taxi, "31"))
	taxi.setHolds(holdsAfter(nil, &taxi, "31"))
	assert.False(t, said(taxi, "25R"), "the last one")

	taxi.setHolds([]HoldPoint{{Runway: "31", Line: "a"}, {Runway: "19R", Line: "c"}})
	assert.False(t, said(taxi, "31"), "a line of the runway it departs from is where it stops")

	assert.Nil(t, beyondTheRunway(nil, taxi, "19R", handoffForDeparture).anotherCrossing)
	taxi.Destination, taxi.DestinationRunway = "Gate 1", false
	assert.Nil(t, beyondTheRunway(nil, taxi, "31", handoffForCrossing).anotherCrossing, "nothing to depart from")
}
