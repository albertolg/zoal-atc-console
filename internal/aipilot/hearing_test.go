package aipilot_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// aRealPilot is one real pilot on Ground, who can be made to leave.
type aRealPilot struct {
	mu   sync.Mutex
	gone bool
}

func (p *aRealPilot) leave() { p.mu.Lock(); p.gone = true; p.mu.Unlock() }

func (p *aRealPilot) Get(_ context.Context, id string) (flight.Record, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return flight.Record{ID: id, Connected: !p.gone, ActiveFrequencyHz: 121900000, ObservedAt: time.Now()}, true, nil
}

type hearingRig struct {
	*rig
	hearings *redisstore.HearingStore
	listener *aRealPilot
	announce aipilot.Announcement
}

func newHearingRig(t *testing.T) *hearingRig {
	t.Helper()
	shared, own, streams := openConsole(t)
	h := &hearingRig{rig: &rig{streams: streams, own: own,
		heard: make(chan aipilot.Heard, 8), slept: make(chan time.Duration, 8)},
		hearings: redisstore.NewHearingStore(shared), listener: &aRealPilot{}}
	var err error
	h.cockpit, err = aipilot.NewCockpit(own, h.streams, aipilot.CockpitConfig{
		Consumer: "console-a", TelemetryEvery: 50 * time.Millisecond,
		Heard:    func(heard aipilot.Heard) { h.heard <- heard },
		Sleep:    func(_ context.Context, d time.Duration) error { h.slept <- d; return nil },
		Hearings: h.hearings, Listeners: h.listener,
		Announce: func(ctx context.Context, _, id string, _ contract.FrequencyHz, _ string) (aipilot.Announcement, error) {
			announced := h.announce
			if announced.Hearing != "" {
				announced.Hearing = id
				if err := h.hearings.Expect(ctx, id, 121900000, frequency.Site{}, []string{"real-a"}, time.Minute); err != nil {
					return aipilot.Announcement{}, err
				}
			}
			return announced, nil
		},
	}, nil)
	require.NoError(t, err)
	require.NoError(t, h.cockpit.Board(t.Context(), aircraft, parked))
	t.Cleanup(func() { _ = h.cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	return h
}

// none reads a stream for a moment and expects nothing of a type on it.
func (r *rig) none(t *testing.T, stream string, want event.Type) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, r.streams.EnsureGroup(ctx, stream, "test"))
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		deliveries, err := r.streams.ReadNew(ctx, stream, "test", "t", 16, 100*time.Millisecond)
		require.NoError(t, err)
		for _, d := range deliveries {
			require.NotEqual(t, want, d.Event.Type, "nothing yet on %s", stream)
		}
	}
}

func (h *hearingRig) sendAwaited(t *testing.T, epoch uint64, hearing string) {
	t.Helper()
	envelope, err := gateway.NewAwaitedEnvelope("tx-1:egress", time.Now(), aircraft.FlightID, epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 7, FrequencyHz: 121900000,
			Text: "Air Canada four fifty one, taxi via Alpha."}, nil, hearing, false)
	require.NoError(t, err)
	_, err = h.streams.Publish(context.Background(), gateway.EgressStream(aircraft.FlightID), envelope)
	require.NoError(t, err)
}

// saidButNotHeard is an aircraft told to taxi that has said the words out, and
// has acknowledged nothing while the real pilot on its channel is owed them.
func saidButNotHeard(t *testing.T) *hearingRig {
	t.Helper()
	h := newHearingRig(t)
	ctx := context.Background()
	connected := decode[gateway.Connected](t, h.next(t, gateway.PresenceStream, event.TypePluginConnected))
	require.NoError(t, h.hearings.Expect(ctx, "tx-1", 121900000, frequency.Site{}, []string{"real-a"}, time.Minute))
	h.sendAwaited(t, connected.Epoch, "tx-1")
	<-h.slept
	h.none(t, gateway.DeliveryStream, event.TypeDeliveryResult)
	return h
}

// An AI aircraft acknowledges and acts on what it was told only once the real
// pilot on its channel has heard it too (#1135).
func TestAnAIAircraftActsOnlyOnceTheRealPilotHasHeard(t *testing.T) {
	h := saidButNotHeard(t)
	ctx := context.Background()
	assert.Empty(t, h.heard, "nothing acted on yet")

	require.NoError(t, h.hearings.Heard(ctx, "tx-1", "real-a"))
	result := decode[gateway.DeliveryResult](t, h.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.Equal(t, uint64(7), result.Generation)
	<-h.heard
}

// A real pilot who disconnects is nobody to wait for.
func TestADisconnectedPilotHoldsUpNobody(t *testing.T) {
	h := saidButNotHeard(t)
	ctx := context.Background()

	h.listener.leave()
	result := decode[gateway.DeliveryResult](t, h.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.True(t, result.OK)
	owed, err := h.hearings.Owed(ctx, "tx-1")
	require.NoError(t, err)
	assert.Empty(t, owed, "and it is owed no longer")
}

var taxiCall = panel.PilotMenuItem{Key: "request_taxi", Sentence: "Ottawa Ground, ACA451, request taxi"}

// An AI pilot's call reaches the controller only once the real pilot on the
// channel has heard it said (#1135).
func TestAnAICallIsMadeOnlyOnceItHasBeenHeard(t *testing.T) {
	h := newHearingRig(t)
	ctx := context.Background()
	h.announce = aipilot.Announcement{Listeners: 1, Hearing: "yes"}
	require.NoError(t, h.cockpit.Press(ctx, aircraft.FlightID, taxiCall, contract.RoleGround))

	assert.Equal(t, contract.SayingFor(taxiCall.Sentence), <-h.slept, "said out first")
	h.none(t, gateway.PanelStream, event.TypePanelRequest)

	owed, err := h.hearings.Owed(ctx, aircraft.FlightID+"#1:call-1")
	require.NoError(t, err)
	require.Len(t, owed, 1)
	require.NoError(t, h.hearings.Heard(ctx, aircraft.FlightID+"#1:call-1", "real-a"))
	request := decode[gateway.PanelRequest](t, h.next(t, gateway.PanelStream, event.TypePanelRequest))
	assert.Equal(t, panel.ActionPilotCall, request.Action)
	assert.Equal(t, contract.FrequencyHz(121900000), request.Radio.FrequencyHz, "on the channel it was said on")
}

// With nobody real listening the call is made at once, as it always was.
func TestAnAICallWithNobodyListeningIsMadeAtOnce(t *testing.T) {
	h := newHearingRig(t)
	require.NoError(t, h.cockpit.Press(context.Background(), aircraft.FlightID, taxiCall, contract.RoleGround))
	request := decode[gateway.PanelRequest](t, h.next(t, gateway.PanelStream, event.TypePanelRequest))
	assert.Equal(t, panel.ActionPilotCall, request.Action)
	assert.Empty(t, h.slept)
}

// Told something on a channel no real pilot can hear, an AI aircraft
// acknowledges and acts on it at once: nobody is listening to the voice, so
// it does not wait out the words.
func TestAnAIAircraftNobodyCanHearActsAtOnce(t *testing.T) {
	h := newHearingRig(t)
	ctx := context.Background()
	connected := decode[gateway.Connected](t, h.next(t, gateway.PresenceStream, event.TypePluginConnected))
	envelope, err := gateway.NewAwaitedEnvelope("tx-1:egress", time.Now(), aircraft.FlightID, connected.Epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 7, FrequencyHz: 121900000,
			Text: "Air Canada four fifty one, taxi via Alpha."}, nil, "", true)
	require.NoError(t, err)
	_, err = h.streams.Publish(ctx, gateway.EgressStream(aircraft.FlightID), envelope)
	require.NoError(t, err)

	result := decode[gateway.DeliveryResult](t, h.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.True(t, result.OK)
	assert.Equal(t, uint64(7), result.Generation)
	<-h.heard
	assert.Empty(t, h.slept, "the words were not waited out")
}
