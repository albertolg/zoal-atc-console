package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Five arrivals to National's runway 19 were put in the air inside one second
// on 13 December. Nearest first, each needs five miles to go from the last.
func TestArrivalsToOneRunwayAreStartedFiveMilesApart(t *testing.T) {
	var flying []arrival
	for _, next := range []arrival{
		{"KDCA", "19", 12}, {"KDCA", "19", 14}, {"KDCA", "19", 16.5}, {"KDCA", "19", 18}, {"KDCA", "19", 24},
	} {
		if roomToLand(flying, next) {
			flying = append(flying, next)
		}
	}
	assert.Equal(t, []arrival{{"KDCA", "19", 12}, {"KDCA", "19", 18}, {"KDCA", "19", 24}}, flying)
}

func TestWhoAnArrivalIsSpacedFrom(t *testing.T) {
	next := arrival{"KORD", "27R", 20}
	assert.True(t, roomToLand([]arrival{{"KORD", "28C", 20}}, next), "another runway")
	assert.True(t, roomToLand([]arrival{{"KMDW", "27R", 20}}, next), "another field")
	assert.False(t, roomToLand([]arrival{{"KORD", "", 22}}, next), "a real pilot, whose runway nobody knows yet")
	assert.False(t, roomToLand([]arrival{{"KORD", "27r", 16}}, next))
	assert.True(t, roomToLand([]arrival{{"KORD", "27R", 15}}, next))
}

func TestAFlightLeftOutIsAskedAboutAgain(t *testing.T) {
	s := quietSpawner(nil)
	now := time.Date(2026, 12, 14, 1, 55, 0, 0, time.UTC)
	assert.False(t, s.waits(7, now))
	s.wait(timetable.Flight{ID: 7}, now, "no_room_to_land", 0)
	assert.True(t, s.waits(7, now.Add(time.Second)))
	assert.False(t, s.waits(7, now.Add(waitFor)))
}
