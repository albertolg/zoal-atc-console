package aipilot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// An AI pilot does not key up while a real pilot's cockpit on the channel is
// still saying what came before, even when no claim is on the channel: it calls
// once that cockpit has played it, or has gone.
func TestAPilotWaitsForTheChannelToBeHeardOut(t *testing.T) {
	for _, settle := range []string{"heard", "gone"} {
		t.Run(settle, func(t *testing.T) {
			ctx := t.Context()
			shared, own, streams := openConsole(t)
			hearings := redisstore.NewHearingStore(shared)
			listener := &aRealPilot{}
			pilots := boardedOnGround(t, own, streams,
				aipilot.PilotsConfig{Occupancy: newBusy(), Hearings: hearings, Listeners: listener})

			require.NoError(t, hearings.Expect(ctx, "taxi-other", 121900000, frequency.Site{}, []string{"real-a"}, time.Minute))
			pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
				Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}}})
			go func() { _ = pilots.Run(ctx) }()

			time.Sleep(500 * time.Millisecond)
			require.Empty(t, pressed(t, ctx, streams), "keyed up over a cockpit still playing")

			if settle == "heard" {
				require.NoError(t, hearings.Heard(ctx, "taxi-other", "real-a"))
			} else {
				listener.leave()
			}
			require.Eventually(t, func() bool { return len(pressed(t, ctx, streams)) > 0 },
				5*time.Second, 20*time.Millisecond, "the call once the channel was heard out")
		})
	}
}

// Nobody keys up into another aircraft's readback, and nobody waits on the
// window kept for their own.
func TestAPilotLeavesTheChannelToAnotherAircraftsReadback(t *testing.T) {
	for _, whose := range []string{"another", "its own"} {
		t.Run(whose, func(t *testing.T) {
			ctx := t.Context()
			shared, _, _ := openConsole(t)
			occupancy := redisstore.NewOccupancyStore(shared)
			pilots, streams := quietPilot(t, occupancy)
			holder := frequency.ReadbackHolder("ai:other")
			if whose == "its own" {
				holder = frequency.ReadbackHolder(aircraft.FlightID)
			}
			start := time.Now()
			require.NoError(t, occupancy.Occupy(ctx, 121900000, frequency.Site{}, holder, start.Add(time.Second)))
			pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
				Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}}})
			go func() { _ = pilots.Run(ctx) }()

			var at time.Time
			require.Eventually(t, func() bool {
				if len(pressed(t, ctx, streams)) > 0 {
					at = time.Now()
					return true
				}
				return false
			}, 5*time.Second, 20*time.Millisecond)
			if whose == "another" {
				require.GreaterOrEqual(t, at.Sub(start), time.Second+frequency.Gap, "keyed up into another aircraft's readback")
			} else {
				require.Less(t, at.Sub(start), time.Second, "waited on its own readback window")
			}
		})
	}
}

// On a channel no real pilot can hear, an AI pilot keys up as soon as it has
// decided to, whoever's claim is on the channel, and marks nothing: the gap it
// waits for is for a person listening.
func TestAPilotNobodyCanHearDoesNotWaitForTheChannel(t *testing.T) {
	ctx := t.Context()
	shared, _, _ := openConsole(t)
	occupancy := redisstore.NewOccupancyStore(shared)
	pilots, streams := quietPilot(t, occupancy,
		func(context.Context, time.Time) func(string, contract.FrequencyHz) bool {
			return func(string, contract.FrequencyHz) bool { return false }
		})
	start := time.Now()
	require.NoError(t, occupancy.Occupy(ctx, 121900000, frequency.Site{}, frequency.ControllerHolder("CYOW_GND"), start.Add(5*time.Second)))
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}}})
	go func() { _ = pilots.Run(ctx) }()

	require.Eventually(t, func() bool { return len(pressed(t, ctx, streams)) > 0 },
		2*time.Second, 20*time.Millisecond, "keyed up over a claim nobody is listening to")
	require.NoError(t, occupancy.Release(ctx, 121900000, frequency.ControllerHolder("CYOW_GND")))
	quiet, err := occupancy.QuietFrom(ctx, 121900000, frequency.Site{}, start)
	require.NoError(t, err)
	require.Equal(t, start, quiet, "and said it was on the air to nobody")
}

// An AI pilot does not key up ahead of an instruction to a real pilot waiting
// for the channel, except to read back what it was just told: the answer to the
// last instruction comes before the next one.
func TestAPilotWaitsBehindAnInstructionForARealPilot(t *testing.T) {
	for _, call := range []string{"a call", "a readback"} {
		t.Run(call, func(t *testing.T) {
			ctx := t.Context()
			shared, _, _ := openConsole(t)
			occupancy := redisstore.NewOccupancyStore(shared)
			bound(t, &aipilot.ReactionMin, &aipilot.ReactionMax, 0, time.Millisecond)
			pilots, streams := quietPilot(t, occupancy)
			start := time.Now()
			require.NoError(t, occupancy.Occupy(ctx, 121900000, frequency.Site{}, frequency.NextUpHolder("CYOW_GND"), start.Add(3*time.Second)))
			item := panel.PilotMenuItem{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}
			if call == "a readback" {
				item = panel.PilotMenuItem{Key: "readback:taxi-1", Label: "Read back", Sentence: "taxi via alpha", Readback: true}
			}
			pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
				Items: []panel.PilotMenuItem{item}})
			go func() { _ = pilots.Run(ctx) }()

			var at time.Time
			require.Eventually(t, func() bool {
				if len(pressed(t, ctx, streams)) > 0 {
					at = time.Now()
					return true
				}
				return false
			}, 8*time.Second, 20*time.Millisecond)
			if call == "a call" {
				require.GreaterOrEqual(t, at.Sub(start), 3*time.Second+frequency.Gap, "keyed up ahead of a real pilot's instruction")
			} else {
				require.Less(t, at.Sub(start), 3*time.Second, "a readback waited behind the next instruction")
			}
		})
	}
}
