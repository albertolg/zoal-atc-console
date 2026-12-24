package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An assignment carries the level the cockpit is to fly, and the fix it is to
// be reached at where it was given as a crossing restriction. A cockpit that
// flies nothing carries nothing.

func TestAnAssignmentCarriesItsLevelAndWhereItIsReached(t *testing.T) {
	input := contract.Input{Flight: contract.FlightView{Callsign: "TEST123"}}

	assert.Nil(t, (&Assignment{}).elements(input), "no level, nothing to fly")
	assert.Nil(t, (&Assignment{AltitudeFt: -1000}).elements(input))

	level := (&Assignment{AltitudeFt: 38000}).elements(input)
	assert.Len(t, level, 1)
	assert.Empty(t, level[0].Fix, "not a crossing restriction")

	crossing := (&Assignment{AltitudeFt: 11000, Crossing: "WYNDE"}).elements(input)
	assert.Len(t, crossing, 1)
	assert.Equal(t, "WYNDE", crossing[0].Fix, "cross WYNDE at and maintain one one thousand")
}
