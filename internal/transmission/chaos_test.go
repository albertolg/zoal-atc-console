package transmission_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// Nothing here fails cleanly in production. A console is killed by a deploy, an
// autoscaler or a machine, and it is killed in the middle of whatever it was
// doing — which, for this system, is somebody waiting for an answer on the
// radio. What the design claims is that the work survives the instance holding
// it: these are that claim, run against real Redis rather than argued for.

// The controller that was going to answer this pilot dies between reading the
// transcript and acknowledging it. Another instance is already in the group.
func TestAPilotIsStillAnsweredWhenTheControllerWorkingThemDies(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")

	// A second controller in the same group, which is the production shape: the
	// consumer name is the instance, and the group is the role.
	standby, keepStandby := context.WithCancel(t.Context())
	defer keepStandby()

	a := f.dial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "orphaned"})
	a.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "orphaned", groundChannelMHz)

	// The instance that would have taken this turn stops existing the moment
	// the pilot keys up, before anything of theirs has been acknowledged. The
	// replacement joins the group afterwards, with nothing handed over: what it
	// finds is a pending entry in Redis and nothing else.
	a.transmit(1)
	f.kill()
	f.controller(standby, "standby-instance")

	frame, spoke := a.hearRadio(20 * time.Second)
	require.True(t, spoke, "the turn died with the console that was holding it")
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok, "expected an atc_reply, got %T", frame)
	assert.Contains(t, strings.ToLower(reply.Text), "you are readable")

	// Exactly one, not two. Both instances may have run the turn; the outcome
	// is committed under one identity, so only one set of words reaches the
	// radio however many consoles touched it.
	second, again := a.hearRadio(2 * time.Second)
	assert.False(t, again, "the pilot was answered twice: %#v", second)
}

// The aircraft leg is the one that cannot be recovered somewhere else, so what
// it does when shared state is unreachable matters more than most. A pilot who
// drops still leaves the facility consistent: the flight is released, the turn
// they were mid-way through is abandoned rather than half-published, and the
// console keeps working the pilots who are still there.
func TestOnePilotDroppingDoesNotDisturbAnother(t *testing.T) {
	t.Parallel()
	f := newFacility(t, "San Francisco Ground, radio check")

	staying := f.dial()
	staying.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "staying"})
	staying.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "staying", groundChannelMHz)

	leaving := f.dial()
	leaving.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "leaving"})
	leaving.say(tunedTo(groundChannelMHz))
	requireTunedTo(t, f, "leaving", groundChannelMHz)

	// Mid-transmission, and then gone: the start and the audio arrive, the end
	// never does.
	leaving.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 1,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	require.NoError(t, leaving.conn.CloseNow())

	staying.transmit(1)
	frame, spoke := staying.hearRadio(20 * time.Second)
	require.True(t, spoke, "one pilot leaving took the facility with them")
	reply, ok := frame.(*wire.ATCReply)
	require.True(t, ok, "expected an atc_reply, got %T", frame)
	assert.Contains(t, strings.ToLower(reply.Text), "you are readable")

	// And the aircraft that left is no longer someone the console believes it
	// can talk to.
	require.Eventually(t, func() bool {
		record, found, err := f.flights.Get(t.Context(), "leaving")
		return err == nil && (!found || !record.Connected)
	}, 10*time.Second, 50*time.Millisecond, "the flight that dropped is still connected")
}
