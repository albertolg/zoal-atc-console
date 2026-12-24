package aipilot_test

import (
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// A flight in at its stand is over. Ground offering pushback to an aircraft
// on a stand cannot tell it from one about to leave, and at Ottawa the AI
// pilot pressed it two minutes after arriving and flew from its destination
// again. It still reads back what it is told.
func TestAnArrivedPilotAsksForNothingMore(t *testing.T) {
	ctx := t.Context()
	_, own, streams := openConsole(t)
	bound(t, &aipilot.ReactionMin, &aipilot.ReactionMax, 0, time.Millisecond)
	var arrived atomic.Bool
	arrived.Store(true)
	pilots := boardedOnGround(t, own, streams, aipilot.PilotsConfig{Arrived: func(string) bool { return arrived.Load() }})
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "pushback", Label: "Pushback", Sentence: "request pushback", Expected: true}}})
	go func() { _ = pilots.Run(ctx) }()

	var keys []string
	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		keys = append(keys, pressed(t, ctx, streams)...)
	}
	assert.Empty(t, keys, "in at its gate, it asks for nothing")

	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 3,
		Items: []panel.PilotMenuItem{{Key: "readback:abc", Label: "Read back", Sentence: "holding position", Readback: true},
			{Key: "pushback", Label: "Pushback", Sentence: "request pushback", Expected: true}}})
	require.Eventually(t, func() bool {
		keys = append(keys, pressed(t, ctx, streams)...)
		return slices.Contains(keys, "readback:abc")
	}, 3*time.Second, 20*time.Millisecond, "what it is told it still reads back")
	assert.NotContains(t, keys, "pushback")
}
