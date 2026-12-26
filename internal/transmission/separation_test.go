package transmission_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// climbForTraffic is an instruction that keeps an aircraft apart from traffic.
var climbForTraffic = contract.Transmission{
	Category: contract.CategoryInstruction, Text: "climb for traffic", Separates: true,
}

// At a simulated O'Hare 94 of 183 climbs and descents for traffic were dropped as
// out of date behind routine calls. They go ahead of those, after an alert.
func TestASeparationInstructionIsSaidAheadOfRoutineCalls(t *testing.T) {
	f := newFrequency(t)
	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	after := func(at time.Duration) time.Time { return f.now.Add(at) }
	f.decideFor("another", "routine", after(0), contract.Transmission{Category: contract.CategoryInstruction, Text: "routine"})
	f.decideFor("another", "advisory", after(time.Second), contract.Transmission{Category: contract.CategoryAdvisory, Text: "advisory"})
	f.decideTransmission("climb", after(2*time.Second), climbForTraffic)
	alert := climbForTraffic
	alert.Category, alert.Text = contract.CategorySafetyAlert, "alert"
	f.decideTransmission("alert", after(3*time.Second), alert)
	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	f.decideTransmission("last", after(4*time.Second), contract.Transmission{Category: contract.CategoryInstruction, Text: "last"})

	assert.Equal(t, []string{"alert", "climb for traffic", "routine", "advisory", "last"}, f.aired())
}

// It talks over nobody: a real pilot on the air and the readback after are waited
// for, and aircraft the console flies are kept off the channel for it.
func TestASeparationInstructionWaitsForAClearChannel(t *testing.T) {
	occupancy := redisstore.NewOccupancyStore(sharedRedis(t))
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Occupancy = occupancy })
	until := f.now.Add(2 * time.Second)
	require.NoError(t, occupancy.Occupy(t.Context(), airtimeChannel, channel.Site{}, channel.PilotHolder("pilot"), until))
	f.decideFor("ai:1", "climb", f.now, climbForTraffic)
	assert.Empty(t, f.aired(), "a pilot is on the air")

	later := f.now.Add(3500 * time.Millisecond)
	quiet, err := occupancy.QuietFrom(t.Context(), airtimeChannel, channel.Site{}, later)
	require.NoError(t, err)
	assert.True(t, quiet.After(later), "the next AI pilot to call finds the channel held")
}

// The channel kept for a routine instruction to a real pilot, at this position
// or another on it, does not hold up one for separation.
func TestASeparationInstructionIsNotHeldUpByTheNextRoutineOne(t *testing.T) {
	occupancy := redisstore.NewOccupancyStore(sharedRedis(t))
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) { cfg.Occupancy = occupancy })
	require.NoError(t, occupancy.Occupy(t.Context(), airtimeChannel, channel.Site{},
		channel.NextUpHolder("CYOW_TWR"), f.now.Add(3*time.Second)))
	f.decideFor("ai:1", "climb", f.now, climbForTraffic)
	assert.Equal(t, []string{"climb for traffic"}, f.aired())
}

// talking is a channel somebody is still speaking on until it is switched off.
type talking struct {
	channel.Hearings
	on bool
}

func (*talking) Expect(context.Context, string, contract.FrequencyHz, channel.Site, []string, time.Duration) error {
	return nil
}

func (b *talking) OwedOn(context.Context, contract.FrequencyHz, channel.Site) (map[string][]string, error) {
	if !b.on {
		return nil, nil
	}
	return map[string][]string{"said": {"pilot"}}, nil
}

// Only an instruction for separation goes back before its turn. A routine call or
// an advisory out of date stays in line until it is reached, and in its order:
// Departure takes word that its reminder was dropped as word that the line has got
// that far. The other aircraft's calls keep their order too.
func TestOnlySeparationInstructionsAreDroppedBeforeTheirTurn(t *testing.T) {
	busy := &talking{on: true}
	at := time.Now().UTC().Truncate(time.Millisecond)
	f := newFrequency(t, func(cfg *transmission.WorkerConfig) {
		cfg.Hearings, cfg.Now = busy, func() time.Time { return at }
	})
	say := func(flightID, id string, after time.Duration, category contract.TransmissionCategory, separates bool, stands time.Duration) {
		said := contract.Transmission{Category: category, Text: id, Separates: separates}
		if stands > 0 {
			said.StaleAt = at.Add(stands)
		}
		f.decideFor(flightID, id, at.Add(after), said)
	}
	say("first", "level", 0, contract.CategoryInstruction, false, 0)
	say("second", "reminder", time.Millisecond, contract.CategoryInstruction, false, 2*time.Second)
	say("third", "advisory", 2*time.Millisecond, contract.CategoryAdvisory, false, 2*time.Second)
	say("second", "handoff", 3*time.Millisecond, contract.CategoryInstruction, false, 0)
	say("fourth", "climb", 4*time.Millisecond, contract.CategoryInstruction, true, time.Hour)
	say("fifth", "late climb", 5*time.Millisecond, contract.CategoryInstruction, true, 2*time.Second)

	// dropped is what has gone back to the role since it was last asked.
	dropped := func() (ids []string) {
		stream := atcruntime.InputStreamFor(contract.RoleGround, "any pilot")
		require.NoError(t, f.streams.EnsureGroup(t.Context(), stream, "dropped"))
		told, err := f.streams.ReadNew(t.Context(), stream, "dropped", "reader", 8, 50*time.Millisecond)
		require.NoError(t, err)
		for _, delivery := range told {
			var input contract.Input
			require.NoError(t, json.Unmarshal(delivery.Event.Payload, &input))
			assert.Equal(t, contract.DeliveryStale, input.Delivery.Reason)
			ids = append(ids, input.Delivery.TransmissionID)
		}
		return ids
	}
	at = at.Add(3 * time.Second)
	say("sixth", "last", 0, contract.CategoryInstruction, false, 0)
	assert.Empty(t, f.aired(), "a cockpit is still saying the last thing")
	assert.Equal(t, []string{"late climb"}, dropped(), "behind another, and told at once; the rest when the line gets to them")

	at = at.Add(time.Second)
	busy.on = false
	say("sixth", "over", 0, contract.CategoryInstruction, false, 0)
	assert.Equal(t, []string{"climb", "level", "handoff", "last", "over"}, f.aired())
	assert.Equal(t, []string{"reminder", "advisory"}, dropped())
}
