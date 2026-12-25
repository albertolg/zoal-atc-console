package approach_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An arrival handed over too high to come down at a normal rate in the distance
// left is told to expedite its descent (FAA JO 7110.65 4-5-7).
func TestAnArrivalHandedOverAboveTheProfileIsToldToExpedite(t *testing.T) {
	h, said := expecting(t, judging("check_in", 0.95, nil), relativeTo(40, 6, 99, 29000))

	assert.Contains(t, said, "Descend and maintain three thousand")
	assert.Contains(t, said, "expedite descent")
	assert.True(t, approachState(t, h).Assigned.Expedite)
}

// An arrival on the profile, or under it, comes down at its own rate.
func TestAnArrivalOnTheProfileIsNotHurried(t *testing.T) {
	h, said := expecting(t, judging("check_in", 0.95, nil), relativeTo(40, 6, 99, 15000))

	assert.Contains(t, said, "Descend and maintain three thousand")
	assert.NotContains(t, said, "expedite")
	assert.False(t, approachState(t, h).Assigned.Expedite)
}
