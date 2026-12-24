package gateway_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// twoConsoles are two consoles behind one load balancer, sharing one Redis.
func twoConsoles(t *testing.T, cfg gateway.Config) (*facility, *facility) {
	t.Helper()
	shared, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = shared.Close() })
	a, b := cfg, cfg
	a.Console, b.Console = "console-old", "console-new"
	return newFacilityOn(t, shared, a, ""), newFacilityOn(t, shared, b, "")
}

// A console stopped for a rollout closes its aircraft's sockets and gives
// their flights up before it goes. An upgraded socket is not the HTTP
// server's, so nothing else ever closed one, and on 2 December ACA252's
// redial into the replacing console found its flight still leased to the
// stopped one.
func TestShutdownGivesEveryFlightUp(t *testing.T) {
	t.Parallel()
	f := newFacility(t, gateway.Config{})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "aca252"})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	_, greeted := a.hear(2 * time.Second)
	require.True(t, greeted)

	// One more that has not introduced itself: it holds nothing, and must not
	// keep the console waiting.
	quiet := f.mustDial()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f.server.Shutdown(ctx)
	assert.NoError(t, ctx.Err(), "every socket finished, rather than the wait running out")

	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))
	assert.Equal(t, "aca252", gone.FlightID)
	_, _, held := f.own.Holder(t.Context(), "aca252")
	assert.False(t, held, "given up, not left to run out")

	assert.True(t, a.closed(2*time.Second), "the aircraft was told")
	assert.True(t, quiet.closed(2*time.Second))

	// And a redial that reaches it anyway is turned away rather than served.
	late, _ := f.dial(nil)
	assert.True(t, late == nil || late.closed(2*time.Second))
}

// closed reports whether the console closed this socket in time.
func (a *aircraft) closed(within time.Duration) bool {
	deadline := time.After(within)
	for {
		select {
		case _, open := <-a.heard:
			if !open {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

// A console killed outright gives nothing up, and a console can hear only the
// sockets it holds. What the holder last wrote down is enough: a reconnect
// finding its flight held elsewhere by a socket quiet for longer than a live
// one ever is takes the flight, rather than becoming "#2".
func TestAReconnectTakesItsFlightFromASilentSocketOnAnotherConsole(t *testing.T) {
	t.Parallel()
	cfg := gateway.Config{ReconnectQuiet: 300 * time.Millisecond, LeaseRenew: 100 * time.Millisecond}
	old, fresh := twoConsoles(t, cfg)
	go func() { _ = old.server.Run(t.Context()) }()

	dead := old.mustDial()
	dead.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "aca252"})
	var opened gateway.Connected
	require.True(t, await(t, old.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	// Then nothing: the old console's socket stays open and says no more.

	again := fresh.mustDial()
	again.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "aca252"})

	var reopened gateway.Connected
	require.True(t, await(t, fresh.streams, gateway.PresenceStream, event.TypePluginConnected, &reopened))
	assert.Equal(t, "aca252", reopened.FlightID, "the same flight, not a second one")
	assert.Equal(t, "console-new", reopened.Console)
	assert.Greater(t, reopened.Epoch, opened.Epoch)
	console, epoch, held := fresh.own.Holder(t.Context(), "aca252")
	assert.True(t, held)
	assert.Equal(t, "console-new", console)
	assert.Equal(t, reopened.Epoch, epoch)

	// The old console finds the lease gone at its next renewal and lets its
	// socket go.
	assert.True(t, dead.closed(2*time.Second))
}

// Two sims launched from one X-Plane directory share an installation ID. One
// another console holds that is still flying is not taken: the arrival is a
// flight of its own.
func TestAReconnectLeavesAFlightAnotherConsoleIsStillHearing(t *testing.T) {
	t.Parallel()
	cfg := gateway.Config{ReconnectQuiet: 300 * time.Millisecond, LeaseRenew: 100 * time.Millisecond}
	old, fresh := twoConsoles(t, cfg)
	go func() { _ = old.server.Run(t.Context()) }()

	flying := old.mustDial()
	flying.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "shared"})
	var opened gateway.Connected
	require.True(t, await(t, old.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	flying.report(t.Context(), 50*time.Millisecond)

	second := fresh.mustDial()
	second.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "shared"})
	var arrived gateway.Connected
	require.True(t, await(t, fresh.streams, gateway.PresenceStream, event.TypePluginConnected, &arrived))
	assert.Equal(t, "shared#2", arrived.FlightID)
	console, _, held := old.own.Holder(t.Context(), "shared")
	assert.True(t, held)
	assert.Equal(t, "console-old", console)
}

// A console whose flight was taken over from it learns so only at its next
// renewal, and until then its connection's egress pump is still reading the
// flight's queue, in the same group as the new connection's. Each entry goes
// to one of them, so the old pump took the new connection's greeting and its
// transmissions, refused them on the epoch fence, and acknowledged them: the
// pilot never heard them. A pump hands back what it reads once its lease is
// not the flight's, and stops.
func TestATakenOverConsoleLeavesTheNewConnectionsFramesAlone(t *testing.T) {
	t.Parallel()
	// The old console renews slowly, so its pump outlives the takeover by
	// seconds, as a real one's does by up to a renewal.
	slow := gateway.Config{ReconnectQuiet: 300 * time.Millisecond, LeaseRenew: 4 * time.Second}
	old, fresh := twoConsoles(t, slow)
	go func() { _ = old.server.Run(t.Context()) }()

	dead := old.mustDial()
	dead.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "aca252"})
	var opened gateway.Connected
	require.True(t, await(t, old.streams, gateway.PresenceStream, event.TypePluginConnected, &opened))
	_, greeted := dead.hear(2 * time.Second)
	require.True(t, greeted)

	again := fresh.mustDial()
	again.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "aca252"})
	var reopened gateway.Connected
	require.True(t, await(t, fresh.streams, gateway.PresenceStream, event.TypePluginConnected, &reopened))
	require.Equal(t, "aca252", reopened.FlightID)
	_, oldStillOpen := dead.hear(50 * time.Millisecond)
	_ = oldStillOpen

	const sent = 6
	for i := range sent {
		envelope, err := gateway.NewEgressEnvelope(fmt.Sprintf("tx-%d", i), time.Now().UTC(), "aca252", reopened.Epoch,
			&wire.ATCReply{Type: wire.TypeATCReply, Generation: uint64(i + 1), Text: fmt.Sprintf("transmission %d", i)})
		require.NoError(t, err)
		_, err = fresh.streams.Publish(t.Context(), gateway.EgressStream("aca252"), envelope)
		require.NoError(t, err)
		time.Sleep(50 * time.Millisecond)
	}

	greeting, replies := false, map[string]bool{}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (!greeting || len(replies) < sent) {
		frame, spoke := again.hear(time.Until(deadline))
		if !spoke {
			break
		}
		switch frame := frame.(type) {
		case *wire.GUIEvent:
			greeting = true
		case *wire.ATCReply:
			replies[frame.Text] = true
		}
	}
	assert.True(t, greeting, "the new connection's greeting was taken by the old console")
	assert.Len(t, replies, sent, "transmissions for the new connection were taken by the old console")
}
