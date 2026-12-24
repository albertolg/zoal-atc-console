package fleet

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// flownClaimer is the claiming half of one console's spawner, and what it
// logged.
func flownClaimer(t *testing.T, client *redisstore.Client, console string) (*spawner, *bytes.Buffer) {
	t.Helper()
	claims, err := redisstore.NewClaimStore(client, "traffic-flown", time.Hour)
	require.NoError(t, err)
	var logged bytes.Buffer
	s := &spawner{claims: claims, console: console, log: slog.New(slog.NewTextHandler(&logged, nil))}
	s.reset()
	return s, &logged
}

const flownToday = "ai:tt:7:20261224"

// Two consoles find the same flight in the day's timetable, and one flies it.
// The other leaves it alone for refusedFor and then asks again, because the
// first may have given it back.
func TestATimetableFlightIsClaimedByOneConsole(t *testing.T) {
	client := worldRedis(t)
	a, _ := flownClaimer(t, client, "console-a")
	b, _ := flownClaimer(t, client, "console-b")
	flight, now := timetable.Flight{ID: 7}, time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	require.True(t, a.claim(t.Context(), flight, flownToday, now))
	assert.False(t, a.elsewhere(flight.ID, now), "it is flown here")
	require.False(t, b.elsewhere(flight.ID, now), "nobody has been found flying it yet")
	require.False(t, b.claim(t.Context(), flight, flownToday, now))
	assert.True(t, b.elsewhere(flight.ID, now.Add(refusedFor-time.Second)))
	assert.False(t, b.elsewhere(flight.ID, now.Add(refusedFor)), "worth asking about again")

	// Given back even as the console giving it is stopping.
	stopping, stop := context.WithCancel(t.Context())
	stop()
	a.unclaim(stopping, flownToday)
	assert.True(t, b.claim(t.Context(), flight, flownToday, now), "free for the next console")
}

// A claim Redis did not answer is not a win, so two consoles never fly one
// flight, and it is not evidence that another console flies it either: the
// next tick asks again.
func TestAClaimRedisDidNotAnswerFliesNothing(t *testing.T) {
	client := worldRedis(t)
	s, logged := flownClaimer(t, client, "console-a")
	require.NoError(t, client.Close())
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	assert.False(t, s.claim(t.Context(), timetable.Flight{ID: 7}, flownToday, now))
	assert.False(t, s.elsewhere(7, now))
	logged.Reset()
	s.unclaim(t.Context(), flownToday)
	assert.Contains(t, logged.String(), flownToday, "a flight not given back is said to be, since nobody can fly it")
}

// A console alone claims nothing, and every flight is its own.
func TestAConsoleAloneFliesEveryTimetableFlight(t *testing.T) {
	s := &spawner{}
	s.reset()
	now := time.Now()
	for range 2 {
		assert.True(t, s.claim(t.Context(), timetable.Flight{ID: 7}, flownToday, now))
		s.unclaim(t.Context(), flownToday)
	}
	assert.False(t, s.elsewhere(7, now))
}
