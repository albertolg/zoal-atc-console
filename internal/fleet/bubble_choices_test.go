package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// The bubble is measured from whichever pilot is nearest, not from the first
// one listed: a flight beside the second pilot is beside a pilot.
func TestTheNearestPilotIsFoundWhereverTheyAreListed(t *testing.T) {
	far, near := milesEast(200), milesEast(10)
	for _, pilots := range [][]motion.Point{{far, near}, {near, far}} {
		d, ok := nearestPilotNM(pilots, ottawa)
		require.True(t, ok)
		assert.InDelta(t, 10, d, 0.01)
		assert.True(t, insideBubble(pilots, ottawa))
	}
}

// Two flights as near as each other are taken by ID, so the order the
// timetable answers in does not decide which one gets the last place.
func TestEquallyNearFlightsAreChosenByTheirID(t *testing.T) {
	at := milesEast(10)
	chosen := chooseInBubble([]motion.Point{ottawa},
		[]candidate{{ID: "c", Position: at}, {ID: "a", Position: at}, {ID: "b", Position: at}}, nil, roomAfter([]motion.Point{ottawa}, 0))
	assert.Equal(t, []candidate{{ID: "a", Position: at}, {ID: "b", Position: at}, {ID: "c", Position: at}}, chosen)
}
