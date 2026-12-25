package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// Arrivals started together: nearest first, each needs two minutes from the last,
// which is five miles on the final.
func TestArrivalsToOneRunwayAreStartedTwoMinutesApart(t *testing.T) {
	var flying []arrival
	for _, next := range []arrival{
		{"KDCA", "19", 5}, {"KDCA", "19", 7}, {"KDCA", "19", 9.5}, {"KDCA", "19", 11}, {"KDCA", "19", 24},
	} {
		if roomToLand(flying, next) {
			flying = append(flying, next)
		}
	}
	assert.Equal(t, []arrival{{"KDCA", "19", 5}, {"KDCA", "19", 11}, {"KDCA", "19", 24}}, flying)
}

func TestWhoAnArrivalIsSpacedFrom(t *testing.T) {
	next := arrival{"KORD", "27R", 20}
	assert.True(t, roomToLand([]arrival{{"KORD", "28C", 20}}, next), "another runway")
	assert.True(t, roomToLand([]arrival{{"KMDW", "27R", 20}}, next), "another field")
	assert.False(t, roomToLand([]arrival{{"KORD", "", 22}}, next), "a real pilot, whose runway nobody knows yet")
	assert.False(t, roomToLand([]arrival{{"KORD", "27r", 28}}, next))
	assert.True(t, roomToLand([]arrival{{"KORD", "27R", 29}}, next))
}

// Further out aircraft are faster, so the same two minutes are more miles: 8.4 at
// 250 knots and 14 at 420.
func TestTheGapBetweenArrivalsIsLongerWhereTheyAreFaster(t *testing.T) {
	for _, c := range []struct{ toGoNM, gapNM float64 }{{0, 5}, {20, 8.34}, {100, 14}} {
		first := []arrival{{"KORD", "27R", c.toGoNM}}
		assert.False(t, roomToLand(first, arrival{"KORD", "27R", c.toGoNM + c.gapNM - 0.1}), "%v miles out", c.toGoNM)
		assert.True(t, roomToLand(first, arrival{"KORD", "27R", c.toGoNM + c.gapNM + 0.1}), "%v miles out", c.toGoNM)
	}
}

func TestAFlightLeftOutIsAskedAboutAgain(t *testing.T) {
	s := quietSpawner(nil)
	now := time.Date(2026, 12, 14, 1, 55, 0, 0, time.UTC)
	assert.False(t, s.waits(7, now))
	s.wait(timetable.Flight{ID: 7}, now, "no_room_to_land", 0)
	assert.True(t, s.waits(7, now.Add(time.Second)))
	assert.False(t, s.waits(7, now.Add(waitFor)))
}
