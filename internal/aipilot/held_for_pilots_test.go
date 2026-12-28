package aipilot_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// UAL529 waited fifteen minutes to check in with O'Hare Approach (kord/23, minute
// 27.7) while the controller said something to another of the console's aircraft in
// every gap, and SWA2896 sixteen on the exit of a Denver runway (kden/3, minute 113.4).
// A pilot whose call goes before the others and who has waited HeldAfter is next.
func TestAnArrivalGetsAWordInOnABusyChannel(t *testing.T) {
	inbound := onStand(119.0)(time.Time{})
	inbound.OnGround, inbound.AltitudeFtMSL, inbound.GroundspeedKts = false, 15000, 280
	for name, c := range map[string]struct {
		at   wire.TelemetrySnapshot
		menu panel.PilotMenu
	}{
		"checking in with Approach": {inbound, panel.PilotMenu{FrequencyHz: 119_000_000, Role: contract.RoleApproach, Revision: 2,
			Items: []panel.PilotMenuItem{{Key: "check_in", Label: "Check in", Sentence: "Chicago Approach, 15000 feet", Expected: true}}}},
		"off the runway": {onStand(127.5)(time.Time{}), panel.PilotMenu{FrequencyHz: 127_500_000, Role: contract.RoleGround, Revision: 2,
			Items: []panel.PilotMenuItem{{Key: "taxi_gate", Label: "Taxi to the gate", Sentence: "Denver Ground, request taxi to the gate", Expected: true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			channel := c.menu.FrequencyHz
			shared, own, streams := openConsole(t)
			occupancy := redisstore.NewOccupancyStore(shared)
			bound(t, &aipilot.DwellMin, &aipilot.DwellMax, 0, time.Millisecond)
			bound(t, &aipilot.HeldAfter, &aipilot.HeldAfter, time.Second, time.Second)
			pilots, cockpit, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a"},
				aipilot.PilotsConfig{Occupancy: occupancy, Every: 20 * time.Millisecond}, nil)
			require.NoError(t, err)
			require.NoError(t, cockpit.Board(ctx, aircraft, func(time.Time) wire.TelemetrySnapshot { return c.at }))
			t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
			require.NoError(t, streams.EnsureGroup(ctx, gateway.PanelStream, "test"))

			// The controller keys up the moment the channel is free, as a station's
			// queue does with a routine call to an aircraft the console flies.
			controller := frequency.ControllerHolder("BUSY")
			require.NoError(t, occupancy.Occupy(ctx, channel, frequency.Site{}, controller, time.Now().Add(300*time.Millisecond)))
			go func() {
				for ctx.Err() == nil {
					now := time.Now()
					if quiet, err := occupancy.QuietFrom(ctx, channel, frequency.Site{}, now); err == nil && !quiet.After(now) {
						_ = occupancy.Occupy(ctx, channel, frequency.Site{}, controller, now.Add(300*time.Millisecond))
					}
					time.Sleep(time.Millisecond)
				}
			}()
			pilots.Menu(aircraft.FlightID, c.menu)
			go func() { _ = pilots.Run(ctx) }()

			assert.Eventually(t, func() bool { return len(pressed(t, ctx, streams)) > 0 }, 10*time.Second, 20*time.Millisecond)
		})
	}
}
