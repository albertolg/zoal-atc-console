package aipilot_test

import (
	"context"
	"encoding/json"
	"sync"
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

// A pilot told to contact Ground tunes Ground within seconds of hearing it,
// without waiting for anything else to happen on the frequency.
func TestAPilotTunesTheFrequencyItWasHandedTo(t *testing.T) {
	ctx := t.Context()
	_, own, streams := openConsole(t)
	bound(t, &aipilot.ReactionMin, &aipilot.ReactionMax, 0, time.Millisecond)
	bound(t, &aipilot.TuneMin, &aipilot.TuneMax, 0, time.Millisecond)
	_, cockpit := flyingOnDelivery(t, own, streams)
	egress := gateway.EgressStream(aircraft.FlightID)

	body, err := json.Marshal(panel.PilotMenu{FrequencyHz: 119400000, Role: contract.RoleDelivery, Revision: 4,
		Items: []panel.PilotMenuItem{{Key: "radio_check", Label: "Radio check", Sentence: "radio check"}}})
	require.NoError(t, err)
	menu, err := gateway.NewEgressEnvelope("menu-4", time.Now(), aircraft.FlightID, 0, wire.NewGUIEvent(panel.MenuEvent, body))
	require.NoError(t, err)
	_, err = streams.Publish(ctx, egress, menu)
	require.NoError(t, err)

	handoff, err := gateway.NewInstructionEnvelope("tx-2:egress", time.Now(), aircraft.FlightID, 0,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 2, FrequencyHz: 119400000,
			Text: "Air Canada four fifty-one, readback correct. Contact Ground one two one point niner."},
		[]contract.Element{contract.Contact("Ground", 121900000)})
	require.NoError(t, err)
	_, err = streams.Publish(ctx, egress, handoff)
	require.NoError(t, err)

	require.Eventually(t, func() bool { return cockpit.Tuned(aircraft.FlightID) == 121900000 },
		3*time.Second, 20*time.Millisecond, "tuned %d", cockpit.Tuned(aircraft.FlightID))
}

// A menu published again and again, as after every position report, does not
// hold the pilot's hand off the radio.
func TestARepeatedMenuDoesNotPutOffTheTune(t *testing.T) {
	_, own, streams := openConsole(t)
	pilots, cockpit := flyingOnDelivery(t, own, streams)
	pilots.Heard(aipilot.Heard{FlightID: aircraft.FlightID, Generation: 2, At: time.Now(),
		Elements: []contract.Element{contract.Contact("Ground", 121900000)}})
	menu := panel.PilotMenu{FrequencyHz: 119400000, Role: contract.RoleDelivery,
		Items: []panel.PilotMenuItem{{Key: "radio_check", Label: "Radio check", Sentence: "radio check"}}}
	deadline := time.Now().Add(aipilot.TuneMax + 2*time.Second)
	for time.Now().Before(deadline) && cockpit.Tuned(aircraft.FlightID) != 121900000 {
		menu.Revision++
		pilots.Menu(aircraft.FlightID, menu)
		time.Sleep(200 * time.Millisecond)
	}
	require.Equal(t, contract.FrequencyHz(121900000), cockpit.Tuned(aircraft.FlightID))
}

// Every position on the field publishes menus; the pilot presses the one on
// its radio, whichever arrived last. Delivery's, after every position report,
// buried Ground's taxi request at Ottawa.
func TestThePilotPressesTheMenuOfTheChannelItIsOn(t *testing.T) {
	ctx := t.Context()
	_, own, streams := openConsole(t)
	pilots := boardedOnGround(t, own, streams, aipilot.PilotsConfig{})
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}}})
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 119400000, Role: contract.RoleDelivery, Revision: 5,
		Items: []panel.PilotMenuItem{{Key: "radio_check", Label: "Radio check", Sentence: "radio check"}}})
	go func() { _ = pilots.Run(ctx) }()

	require.Eventually(t, func() bool {
		deliveries, err := streams.ReadNew(ctx, gateway.PanelStream, "test", "t", 16, 50*time.Millisecond)
		require.NoError(t, err)
		for _, d := range deliveries {
			var request gateway.PanelRequest
			if json.Unmarshal(d.Event.Payload, &request) == nil && request.Action == panel.ActionPilotCall {
				var args struct{ Key string }
				_ = json.Unmarshal(request.Payload, &args)
				return args.Key == "taxi_departure"
			}
		}
		return false
	}, 3*time.Second, 50*time.Millisecond)
}

// busy is a channel record in memory: one holder's claim per channel.
type busy struct {
	mu      sync.Mutex
	until   map[contract.FrequencyHz]time.Time
	claimed map[string]time.Time
}

func newBusy() *busy {
	return &busy{until: map[contract.FrequencyHz]time.Time{}, claimed: map[string]time.Time{}}
}

func (b *busy) Occupy(_ context.Context, ch contract.FrequencyHz, _ frequency.Site, holder string, until time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.claimed[holder] = until
	if until.After(b.until[ch]) {
		b.until[ch] = until
	}
	return nil
}

func (b *busy) Release(_ context.Context, ch contract.FrequencyHz, _ string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.until, ch)
	return nil
}

func (b *busy) QuietFrom(_ context.Context, ch contract.FrequencyHz, _ frequency.Site, now time.Time, _ ...string) (time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if q := b.until[ch].Add(frequency.Gap); q.After(now) {
		return q, nil
	}
	return now, nil
}

func pressed(t *testing.T, ctx context.Context, streams *redisstore.Streams) []string {
	t.Helper()
	deliveries, err := streams.ReadNew(ctx, gateway.PanelStream, "test", "t", 16, 20*time.Millisecond)
	require.NoError(t, err)
	var keys []string
	for _, d := range deliveries {
		var request gateway.PanelRequest
		if json.Unmarshal(d.Event.Payload, &request) == nil && request.Action == panel.ActionPilotCall {
			var args struct{ Key string }
			_ = json.Unmarshal(request.Payload, &args)
			keys = append(keys, args.Key)
		}
	}
	return keys
}

func quietPilot(t *testing.T, occupancy frequency.Occupancy,
	audible ...func(context.Context, string, contract.FrequencyHz, time.Time) bool) (*aipilot.Pilots, *redisstore.Streams) {
	t.Helper()
	_, own, streams := openConsole(t)
	config := aipilot.PilotsConfig{Occupancy: occupancy}
	if len(audible) > 0 {
		config.Audible = audible[0]
	}
	return boardedOnGround(t, own, streams, config), streams
}

// A pilot does not key up over somebody else: it waits for the channel to
// fall quiet, then says it is on the air for as long as its call takes.
func TestAPilotWaitsForAQuietChannel(t *testing.T) {
	ctx := t.Context()
	occupancy := newBusy()
	pilots, streams := quietPilot(t, occupancy)
	start := time.Now()
	require.NoError(t, occupancy.Occupy(ctx, 121900000, frequency.Site{}, "controller:CYOW_GND", start.Add(600*time.Millisecond)))
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi to the runway", Expected: true}}})
	go func() { _ = pilots.Run(ctx) }()

	var at time.Time
	require.Eventually(t, func() bool {
		if keys := pressed(t, ctx, streams); len(keys) > 0 {
			at = time.Now()
			return true
		}
		return false
	}, 5*time.Second, 20*time.Millisecond)
	require.GreaterOrEqual(t, at.Sub(start), 600*time.Millisecond+frequency.Gap, "keyed up over the controller")
	occupancy.mu.Lock()
	defer occupancy.mu.Unlock()
	until, held := occupancy.claimed[frequency.PilotHolder(aircraft.FlightID)]
	require.True(t, held, "the pilot did not say it was on the air")
	require.Greater(t, until.Sub(at), time.Second, "on the air for as long as the call takes")
}

// A call that cannot get a word in is let go for a while and tried again,
// as a pilot on a congested frequency does. Under sixty aircraft at Toronto a
// pilot that waited for the menu to change instead never called again.
func TestAPilotOnABusyChannelTriesAgainLater(t *testing.T) {
	ctx := t.Context()
	giveUp := aipilot.GiveUpAfter
	t.Cleanup(func() { aipilot.GiveUpAfter = giveUp })
	aipilot.GiveUpAfter = 200 * time.Millisecond
	bound(t, &aipilot.BackoffMin, &aipilot.BackoffMax, 3*time.Second, 3*time.Second)
	occupancy := newBusy()
	pilots, streams := quietPilot(t, occupancy)
	start := time.Now()
	require.NoError(t, occupancy.Occupy(ctx, 121900000, frequency.Site{}, "pilot:chatty", start.Add(time.Hour)))
	pilots.Menu(aircraft.FlightID, panel.PilotMenu{FrequencyHz: 121900000, Role: contract.RoleGround, Revision: 2,
		Items: []panel.PilotMenuItem{{Key: "taxi_departure", Label: "Taxi", Sentence: "request taxi", Expected: true}}})
	go func() { _ = pilots.Run(ctx) }()

	// Held past the pilot's second look, by which time it has given up; the
	// channel then falls quiet, and nothing is pressed until the backoff.
	time.Sleep(1500 * time.Millisecond)
	require.NoError(t, occupancy.Release(ctx, 121900000, "pilot:chatty"))
	var at time.Time
	require.Eventually(t, func() bool {
		if len(pressed(t, ctx, streams)) > 0 {
			at = time.Now()
			return true
		}
		return false
	}, 10*time.Second, 20*time.Millisecond, "the call was never tried again")
	assert.GreaterOrEqual(t, at.Sub(start), 3500*time.Millisecond, "tried again before its backoff")
}
