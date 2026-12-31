package fleet

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

var ottawa = motion.At(45.32, -75.67)

func milesEast(n float64) motion.Point { return motion.Destination(ottawa, 90, n) }

func TestTheBubbleIsThirtyMilesAndLetsGoAtThirtyFive(t *testing.T) {
	pilots := []motion.Point{ottawa, motion.At(43.68, -79.63)}
	d, ok := nearestPilotNM(pilots, milesEast(10))
	assert.True(t, ok)
	assert.InDelta(t, 10, d, 0.01)
	_, ok = nearestPilotNM(nil, ottawa)
	assert.False(t, ok)
	assert.True(t, insideBubble(pilots, milesEast(29)))
	assert.False(t, insideBubble(pilots, milesEast(31)))
	assert.False(t, outsideBubble(pilots, milesEast(33)), "between the two: still flown")
	assert.True(t, outsideBubble(pilots, milesEast(36)))
	assert.True(t, outsideBubble(nil, ottawa), "no pilots, nothing flown")
	assert.False(t, insideBubble(nil, ottawa))
}

func TestChooseTakesTheNearestUpToTheCap(t *testing.T) {
	pilots := []motion.Point{ottawa}
	candidates := []candidate{{ID: "far", Position: milesEast(25)}, {ID: "out", Position: milesEast(40)},
		{ID: "near", Position: milesEast(5)}, {ID: "mid", Position: milesEast(15)}, {ID: "flown", Position: milesEast(1)}}
	chosen := chooseInBubble(pilots, candidates, map[string]bool{"flown": true}, roomAfter(pilots, 1))
	var ids []string
	for _, c := range chosen {
		ids = append(ids, c.ID)
	}
	assert.Equal(t, []string{"near", "mid", "far"}, ids)

	assert.Len(t, chooseInBubble(pilots, candidates, nil, roomAfter(pilots, fleetCap-1)), 1, "one more fits under the cap")
	assert.NotNil(t, chooseInBubble(pilots, candidates, nil, roomAfter(pilots, fleetCap)))
	assert.Empty(t, chooseInBubble(pilots, candidates, nil, roomAfter(pilots, fleetCap)))
	assert.Empty(t, chooseInBubble(nil, candidates, nil, roomAfter(nil, 0)))
}
