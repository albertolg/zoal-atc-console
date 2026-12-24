package transmission_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// A routine transmission to an aircraft the console flies ranks after every
// routine one to a real pilot; a safety alert is first whoever it is for.
func TestARoutineTransmissionToAnAIAircraftRanksBehindARealPilots(t *testing.T) {
	ai := "ai:tt:5027:20261128"
	assert.Equal(t, transmission.DutyRoutine, transmission.DutyFor(contract.CategoryInstruction, airtimeFlight))
	assert.Equal(t, transmission.DutySimulated, transmission.DutyFor(contract.CategoryInstruction, ai))
	assert.Equal(t, transmission.DutyImmediate, transmission.DutyFor(contract.CategorySafetyAlert, ai))
}

// Into Chicago on 28 November Approach's "make left three-sixty" for ACA252
// waited 56 seconds while the AI traffic on the channel kept calling (#1211).
// An instruction to a real pilot that finds the channel busy holds it for
// itself: an AI pilot about to call sees the channel in use until it has been
// said, and the instruction itself does not.
func TestAnInstructionToARealPilotHoldsTheBusyChannel(t *testing.T) {
	ctx := t.Context()
	client := sharedRedis(t)
	occupancy := redisstore.NewOccupancyStore(client)
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Occupancy = occupancy })

	// An AI pilot is on the air for two more seconds.
	require.NoError(t, occupancy.Occupy(ctx, airtimeChannel, channel.Site{}, channel.PilotHolder("ai:tt:1"), f.now.Add(2*time.Second)))
	f.decide("turn-1", contract.CategoryInstruction, "Test one twenty three, make left three-sixty.", f.now)
	assert.Empty(t, f.spoken(), "it waits for the AI pilot to finish")

	// Past the AI pilot's claim and the gap after it (3 s), inside the hold.
	later := f.now.Add(3500 * time.Millisecond)
	quiet, err := occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, later)
	require.NoError(t, err)
	assert.True(t, quiet.After(later), "the next AI pilot to call finds the channel held")
	own, err := occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, later, channel.NextUpHolder(airtimeStation))
	require.NoError(t, err)
	assert.False(t, own.After(later), "the instruction it is held for is not held up by it")
}

// Memphis Ground is on 121.9 too, and a pilot keyed up there does not hold up
// Ottawa's reply; one at Ottawa does (#1384).
func TestAVoiceOutOfRangeDoesNotHoldUpAReply(t *testing.T) {
	for name, tc := range map[string]struct {
		at    geo.Point
		waits bool
	}{
		"at Memphis": {geo.At(35.042, -89.977), false},
		"at Ottawa":  {geo.At(45.326, -75.646), true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			client := sharedRedis(t)
			occupancy, hearings := redisstore.NewOccupancyStore(client), redisstore.NewHearingStore(client)
			f := newFrequency(t, func(cfg *transmission.WorkerConfig) {
				cfg.Occupancy, cfg.Hearings = occupancy, hearings
			})
			require.NoError(t, occupancy.Occupy(ctx, airtimeChannel, channel.FieldSite(tc.at),
				channel.PilotHolder("another"), f.now.Add(20*time.Second)))
			require.NoError(t, hearings.Expect(ctx, "said-there", airtimeChannel, channel.FieldSite(tc.at),
				[]string{"another"}, time.Minute))

			f.decide("turn-1", contract.CategoryInstruction, "Test one twenty three, taxi via Alfa.", f.now)
			assert.Equal(t, tc.waits, len(f.spoken()) == 0)
		})
	}
}
