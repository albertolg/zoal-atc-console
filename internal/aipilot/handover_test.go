package aipilot_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A cockpit holds a reply unacknowledged while it says it out, so a handover in
// that window leaves the reply pending under the old console's name. The
// cockpit that takes the aircraft over hears what was left, and an older
// lease's frame is reported not played, so the controller says it again.
func TestACockpitTakingAnAircraftOverHearsWhatTheLastOneLeft(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	stream := gateway.EgressStream(aircraft.FlightID)
	require.NoError(t, r.streams.EnsureGroup(ctx, stream, gateway.EgressGroup))
	left, err := gateway.NewEgressEnvelope("tx-left:egress", time.Now(), aircraft.FlightID, 999,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 11, Text: "Air Canada four fifty one, readback correct."})
	require.NoError(t, err)
	_, err = r.streams.Publish(ctx, stream, left)
	require.NoError(t, err)
	taken, err := r.streams.ReadNew(ctx, stream, gateway.EgressGroup, "console-gone", 16, 50*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, taken, 1, "the last console took it off the radio and stopped")

	require.NoError(t, r.cockpit.Board(ctx, aircraft, parked))
	t.Cleanup(func() { _ = r.cockpit.Leave(context.Background(), aircraft.FlightID, "test") })

	result := decode[gateway.DeliveryResult](t, r.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.Equal(t, uint64(11), result.Generation)
	assert.False(t, result.OK, "heard under another lease: reported not played")
}

// An aircraft let go while a reply is being said to it has not heard it. The
// reply is left for the console that flies it on, which reports it not played,
// so the controller says it again rather than waiting for ever: UAL436 stood
// on 27L with a take-off clearance it never heard.
func TestAReplyCutOffByAHandoverIsReportedNotPlayed(t *testing.T) {
	_, own, streams := openConsole(t)
	ctx := t.Context()
	saying := make(chan struct{}, 1)
	var heard atomic.Int64
	cockpit, err := aipilot.NewCockpit(own, streams, aipilot.CockpitConfig{Consumer: "console-a",
		Heard: func(aipilot.Heard) { heard.Add(1) },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			saying <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}}, nil)
	require.NoError(t, err)
	require.NoError(t, streams.EnsureGroup(ctx, gateway.DeliveryStream, "test"))
	require.NoError(t, cockpit.Board(ctx, aircraft, parked))
	_, epoch, held := own.Holder(ctx, aircraft.FlightID)
	require.True(t, held)
	stream := gateway.EgressStream(aircraft.FlightID)
	cleared, err := gateway.NewEgressEnvelope("tx-cut:egress", time.Now(), aircraft.FlightID, epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 12, Text: "Runway two seven left, cleared for takeoff."})
	require.NoError(t, err)
	_, err = streams.Publish(ctx, stream, cleared)
	require.NoError(t, err)
	<-saying
	require.NoError(t, cockpit.Drop(ctx, aircraft.FlightID, "fleet_lost"))

	require.NoError(t, cockpit.Board(ctx, aircraft, parked))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	var results []event.Delivery
	require.Eventually(t, func() bool {
		results, err = streams.ReadNew(ctx, gateway.DeliveryStream, "test", "t", 16, 50*time.Millisecond)
		return err == nil && len(results) > 0
	}, 3*time.Second, 10*time.Millisecond)
	result := decode[gateway.DeliveryResult](t, results[0].Event)
	assert.Equal(t, uint64(12), result.Generation)
	assert.False(t, result.OK)
	assert.Zero(t, heard.Load(), "nor does its pilot act on it")
}

// What the last console left is read once its lease has come over, because it
// saves the aircraft just before giving the lease up. An aircraft whose state
// cannot be read is not taken on, and is left free for whoever can.
func TestWhatTheLastConsoleLeftIsReadUnderTheLease(t *testing.T) {
	_, own, streams := openConsole(t)
	cockpit, err := aipilot.NewCockpit(own, streams, aipilot.CockpitConfig{Consumer: "console-a"}, nil)
	require.NoError(t, err)
	unread := errors.New("unread")
	err = cockpit.Resume(t.Context(), aircraft, parked, func(ctx context.Context) (aipilot.Radio, error) {
		_, _, held := own.Holder(ctx, aircraft.FlightID)
		assert.True(t, held)
		return aipilot.Radio{}, unread
	})
	require.ErrorIs(t, err, unread)
	assert.Empty(t, cockpit.Aboard())
	_, _, held := own.Holder(t.Context(), aircraft.FlightID)
	assert.False(t, held)
}

// A departure flown on by another console still calls at its own time.
func TestAPilotHandedOverStillWaitsForItsTimeToCall(t *testing.T) {
	_, own, streams := openConsole(t)
	pilots, _, err := aipilot.NewPilots(own, streams, aipilot.CockpitConfig{Consumer: "console-a"}, aipilot.PilotsConfig{}, nil)
	require.NoError(t, err)
	at := time.Now().Add(20 * time.Minute)
	pilots.ReadyAt(aircraft.FlightID, at)
	left, found := pilots.Snapshot(aircraft.FlightID)
	require.True(t, found)
	pilots.Forget(aircraft.FlightID)
	pilots.Resume(aircraft.FlightID, left)
	again, _ := pilots.Snapshot(aircraft.FlightID)
	assert.True(t, at.Equal(again.ReadyAt))
	assert.False(t, again.ReadyAt.IsZero())
}
