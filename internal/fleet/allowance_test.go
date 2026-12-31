package fleet

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
)

// roomAfter is the room pilots at these places have with this many aircraft
// flown already around the first of them.
func roomAfter(points []motion.Point, flown int) *allowance {
	var pilots []realPilot
	for _, p := range points {
		pilots = append(pilots, realPilot{Position: p})
	}
	return heardRoom(pilots, flown)
}

// heardRoom is the room these pilots have with this many aircraft flown already
// around the first of them.
func heardRoom(pilots []realPilot, flown int) *allowance {
	room := share(pilots, 0)
	for range flown {
		room.count(pilots[0].Position)
	}
	return room
}

var (
	miami      = motion.At(25.7954, -80.2901)
	losAngeles = motion.At(33.9425, -118.4081)
	burbank    = motion.At(34.2007, -118.3587)
	denver     = motion.At(39.8617, -104.6731)
	toronto    = motion.At(43.6772, -79.6306)
)

// On 30 December 2026 a pilot at Miami had no traffic: the fleet was one budget,
// and the aircraft around a cockpit at Los Angeles were all of it. Each pilot has
// their own.
func TestAPilotElsewhereHasTheirOwnAllowance(t *testing.T) {
	pilots := []realPilot{{Position: losAngeles, Flight: "west"}, {Position: miami, Flight: "east"}}
	room := share(pilots, 0)
	for range fleetCap + 9 {
		room.count(losAngeles)
	}
	assert.False(t, room.has(losAngeles), "Los Angeles is full")
	assert.True(t, room.has(miami), "and Miami has had none")

	var candidates []candidate
	for i := range fleetCap + 5 {
		candidates = append(candidates, candidate{ID: fmt.Sprintf("m%02d", i), Position: miami})
	}
	candidates = append(candidates, candidate{ID: "lax", Position: losAngeles})
	chosen := chooseInBubble(pilotPoints(pilots), candidates, nil, room)
	assert.Len(t, chosen, fleetCap, "Miami fills, and nothing more is flown at Los Angeles")
	assert.True(t, room.full())
}

// Two pilots at one field, or at two fields whose bubbles overlap, are worked by
// the same runways and channels, and share one allowance. So do a pilot and the
// field they are descending to.
func TestPilotsNearEachOtherShareAnAllowance(t *testing.T) {
	for _, c := range []struct {
		name   string
		pilots []realPilot
		groups int
	}{
		{"one field", []realPilot{{Position: losAngeles, Flight: "a"}, {Position: losAngeles, Flight: "b"}}, 1},
		{"Los Angeles and Burbank", []realPilot{{Position: losAngeles, Flight: "a"}, {Position: burbank, Flight: "b"}}, 1},
		{"Los Angeles and Miami", []realPilot{{Position: losAngeles, Flight: "a"}, {Position: miami, Flight: "b"}}, 2},
		{"a pilot and the field ahead", []realPilot{{Position: denver, Flight: "a"}, {Position: losAngeles, Flight: "a"}}, 1},
		{"a chain", []realPilot{{Position: losAngeles, Flight: "a"}, {Position: miami, Flight: "b"}, {Position: burbank, Flight: "c"}}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			room := share(c.pilots, 0)
			flown := 0
			for _, p := range c.pilots {
				for room.take(p.Position) {
					flown++
				}
			}
			assert.Equal(t, c.groups*fleetCap, flown)
		})
	}
}

// Past the ceiling every group gets an equal part of it, and none is left with
// nothing because the others were there first.
func TestTheCeilingIsDividedBetweenTheGroups(t *testing.T) {
	pilots := []realPilot{{Position: losAngeles}, {Position: miami}, {Position: denver}, {Position: toronto}}
	const ceiling = 150
	room := share(pilots, ceiling)
	for _, p := range pilots {
		flown := 0
		for room.take(p.Position) {
			flown++
		}
		assert.Equal(t, ceiling/len(pilots), flown)
	}
	assert.True(t, room.full())

	wide := share(pilots, 400)
	for range fleetCap {
		assert.True(t, wide.take(toronto))
	}
	assert.False(t, wide.has(toronto), "a higher ceiling gives no pilot more than their own")
	assert.True(t, wide.has(miami))

	assert.False(t, share(nil, 0).has(miami), "nobody here, nothing flown")
	assert.True(t, share(nil, 0).full())
}
