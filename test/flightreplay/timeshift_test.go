package flightreplay

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

type capturingRunways struct{ asked contract.RunwayHold }

func (c *capturingRunways) Hold(_ context.Context, hold contract.RunwayHold) (contract.RunwayHold, bool, error) {
	c.asked = hold
	return hold, true, nil
}

func (c *capturingRunways) Release(context.Context, string, string, string) error { return nil }

// A hold asked for at the replay's moment lapses that long after the wall
// clock's, and the hold handed back is in the replay's time again. Without it
// every runway in a replay of a past flight was refused as already expired.
func TestARunwayHoldInAReplayLapsesOnTheWallClock(t *testing.T) {
	morning := time.Now().Add(-7 * time.Hour)
	store := &capturingRunways{}
	runways := replayRunways{store: store, clock: newClock(morning)}

	standing, held, err := runways.Hold(context.Background(), contract.RunwayHold{
		Facility: "CYOW", Runway: "07/25", FlightID: "a", Until: morning.Add(2 * time.Minute),
	})
	require.NoError(t, err)
	assert.True(t, held)
	assert.WithinDuration(t, time.Now().Add(2*time.Minute), store.asked.Until, 5*time.Second)
	assert.WithinDuration(t, morning.Add(2*time.Minute), standing.Until, 5*time.Second)
}
