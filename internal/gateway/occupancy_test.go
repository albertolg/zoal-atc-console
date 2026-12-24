package gateway_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// channels records who the gateway says is on each channel. The Redis store
// behind it is tested on its own; what is under test here is that a real
// pilot's push-to-talk is on the record at all (#1102), so staffing counts
// them and an AI pilot does not key up over them.
type channels struct {
	mu      sync.Mutex
	held    map[string]contract.FrequencyHz
	claimed []string
}

func newChannels() *channels { return &channels{held: map[string]contract.FrequencyHz{}} }

func (c *channels) Occupy(_ context.Context, channel contract.FrequencyHz, _ frequency.Site, holder string, _ time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held[holder] = channel
	c.claimed = append(c.claimed, holder)
	return nil
}

func (c *channels) Release(_ context.Context, _ contract.FrequencyHz, holder string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.held, holder)
	return nil
}

func (c *channels) QuietFrom(_ context.Context, _ contract.FrequencyHz, _ frequency.Site, now time.Time, _ ...string) (time.Time, error) {
	return now, nil
}

func (c *channels) holding(holder string) (contract.FrequencyHz, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	channel, ok := c.held[holder]
	return channel, ok
}

func (c *channels) everClaimed(holder string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.claimed, holder)
}

var _ frequency.Occupancy = (*channels)(nil)

func keyUp(a *aircraft, sequence uint64) {
	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: sequence,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
		TransmitCOM: 1, FrequencyHz: 121_900_000,
	})
}

// The button going down claims the channel the aircraft keyed, and the
// transcript closing the turn gives it back.
func TestAPilotKeyingUpHoldsTheChannelUntilTheirWordsArrive(t *testing.T) {
	t.Parallel()
	occupied := newChannels()
	f := newFacility(t, gateway.Config{Occupancy: occupied})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "talker",
		Capabilities: []string{wire.CapabilityLocalSTT}})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	holder := frequency.PilotHolder("talker")
	keyUp(a, 1)
	require.Eventually(t, func() bool { _, ok := occupied.holding(holder); return ok },
		2*time.Second, 10*time.Millisecond, "the key-up claimed nothing")
	channel, _ := occupied.holding(holder)
	assert.Equal(t, contract.FrequencyHz(121_900_000), channel, "the channel the aircraft keyed")

	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 1,
		DurationMS: 900, Model: "m", Text: "Ottawa ground, talker, ready to taxi"})
	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	_, held := occupied.holding(holder)
	assert.False(t, held, "the transcript gave the channel back")
}

// A cancelled turn gives the channel back, and so does a socket that drops
// with the button down: a pilot who is gone is not still talking.
func TestACancelOrADropGivesTheChannelBack(t *testing.T) {
	t.Parallel()
	occupied := newChannels()
	f := newFacility(t, gateway.Config{Occupancy: occupied})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "dropper",
		Capabilities: []string{wire.CapabilityLocalSTT}})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))
	holder := frequency.PilotHolder("dropper")

	keyUp(a, 1)
	require.Eventually(t, func() bool { _, ok := occupied.holding(holder); return ok },
		2*time.Second, 10*time.Millisecond)
	a.say(wire.AudioCancel{Type: wire.TypeAudioCancel, SessionID: "s1", Sequence: 1})
	require.Eventually(t, func() bool { _, ok := occupied.holding(holder); return !ok },
		2*time.Second, 10*time.Millisecond, "the cancel kept the channel")

	keyUp(a, 2)
	require.Eventually(t, func() bool { _, ok := occupied.holding(holder); return ok },
		2*time.Second, 10*time.Millisecond)
	require.NoError(t, a.conn.Close(websocket.StatusNormalClosure, ""))
	var gone gateway.Disconnected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginDisconnected, &gone))
	require.Eventually(t, func() bool { _, ok := occupied.holding(holder); return !ok },
		2*time.Second, 10*time.Millisecond, "the dropped socket kept the channel")
}

// A turn with no channel known claims nothing rather than channel zero.
func TestATurnOnNoKnownChannelClaimsNothing(t *testing.T) {
	t.Parallel()
	occupied := newChannels()
	f := newFacility(t, gateway.Config{Occupancy: occupied})
	a := f.mustDial()
	a.say(wire.Hello{Type: wire.TypeHello, Protocol: 3, ClientID: "unknown-radio",
		Capabilities: []string{wire.CapabilityLocalSTT}})
	var connected gateway.Connected
	require.True(t, await(t, f.streams, gateway.PresenceStream, event.TypePluginConnected, &connected))

	a.say(wire.AudioStart{
		Type: wire.TypeAudioStart, SessionID: "s1", Sequence: 1,
		SampleRateHz: wire.AudioSampleRateHz, Channels: wire.AudioChannels, Format: wire.AudioFormat,
	})
	a.say(wire.Transcript{Type: wire.TypeTranscript, SessionID: "s1", Sequence: 1,
		DurationMS: 900, Model: "m", Text: "radio check"})
	var completed turn.Completed
	require.True(t, await(t, f.streams, turn.CompletedStream, event.TypeTurnCompleted, &completed))
	assert.False(t, occupied.everClaimed(frequency.PilotHolder("unknown-radio")))
}
