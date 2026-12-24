package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A flight is drawn once it is known who it is, and then no more often than
// what it is doing needs: a parked aircraft is not written again a moment
// after it was.
func TestAFlightIsDrawnOnceIdentifiedAndNotAgainBeforeItIsDue(t *testing.T) {
	drawn := traffic.NewMemoryStore(nil)
	f := newSky(&nowhere{}, drawn)
	stand := motion.At(45.33, -75.66)
	f.add("ai:test", motion.Parked(stand, 160, 374, motion.PerformanceOf("A320")), "CYOW", "CYYZ", nil, wire.TelemetrySnapshot{})
	seen := func() []traffic.Participant {
		all, err := drawn.Participants(t.Context(), time.Now(), time.Minute)
		require.NoError(t, err)
		return all
	}

	f.draw(t.Context())
	assert.Empty(t, seen(), "nobody has said whose aircraft it is")

	f.identify("ai:test", "JZA450", "A320", 0xC18001)
	f.draw(t.Context())
	first := seen()
	require.Len(t, first, 1)
	assert.Equal(t, "JZA450", first[0].Callsign)
	assert.Equal(t, "CYYZ", first[0].Destination)

	// A newer sample is there to be drawn, and is not: standing still, the
	// next is due in five seconds.
	f.mu.Lock()
	entry := f.flights["ai:test"]
	entry.trajectory.Append(motion.Sample{At: first[0].ObservedAt.Add(time.Second), State: entry.flight.State})
	f.mu.Unlock()
	f.draw(t.Context())
	require.Len(t, seen(), 1)
	assert.True(t, first[0].ObservedAt.Equal(seen()[0].ObservedAt), "the sample already drawn stands")

	f.mu.Lock()
	entry.drawnAt = time.Now().Add(-drawEveryStill)
	f.mu.Unlock()
	f.draw(t.Context())
	require.Len(t, seen(), 1)
	assert.True(t, seen()[0].ObservedAt.After(first[0].ObservedAt), "five seconds on, it is due")
}

// Each light the flight has on is the light a cockpit draws, and navigation
// lights are always on.
func TestEachLightIsDrawnAsTheFlightSetIt(t *testing.T) {
	for name, c := range map[string]struct {
		state motion.State
		want  uint32
	}{
		"none switched on": {motion.State{}, wire.LightNav},
		"beacon":           {motion.State{Beacon: true}, wire.LightNav | wire.LightBeacon},
		"strobe":           {motion.State{Strobe: true}, wire.LightNav | wire.LightStrobe},
		"taxi":             {motion.State{TaxiLight: true}, wire.LightNav | wire.LightTaxi},
		"landing":          {motion.State{LandingLights: true}, wire.LightNav | wire.LightLanding},
	} {
		assert.Equal(t, c.want, drawnState(c.state).Lights, name)
	}
}

// Pushed back, an aircraft moves the way its tail points while its nose
// stays where it was: drawn with its heading for a track, a cockpit would
// smooth it forward into the terminal.
func TestAPushbackIsDrawnMovingTailFirst(t *testing.T) {
	pushed := drawnState(motion.State{HeadingDeg: 250, Backward: true})
	assert.InDelta(t, 250, pushed.HeadingDeg, 1e-9)
	assert.InDelta(t, 70, pushed.TrackDeg, 1e-9)

	ahead := drawnState(motion.State{HeadingDeg: 250})
	assert.InDelta(t, 250, ahead.TrackDeg, 1e-9)
}
