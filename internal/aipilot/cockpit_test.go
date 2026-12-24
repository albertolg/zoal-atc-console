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
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

type rig struct {
	streams *redisstore.Streams
	own     *redisstore.OwnershipStore
	cockpit *aipilot.Cockpit
	heard   chan aipilot.Heard
	slept   chan time.Duration
}

func newRig(t *testing.T) *rig {
	t.Helper()
	_, own, streams := openConsole(t)
	r := &rig{streams: streams, own: own,
		heard: make(chan aipilot.Heard, 8), slept: make(chan time.Duration, 8)}
	var err error
	r.cockpit, err = aipilot.NewCockpit(own, r.streams, aipilot.CockpitConfig{
		Consumer: "console-a", TelemetryEvery: 50 * time.Millisecond,
		Heard: func(h aipilot.Heard) { r.heard <- h },
		Sleep: func(_ context.Context, d time.Duration) error { r.slept <- d; return nil },
	}, nil)
	require.NoError(t, err)
	return r
}

// board puts the aircraft aboard until the test ends, and is its presence.
func (r *rig) board(t *testing.T) gateway.Connected {
	t.Helper()
	require.NoError(t, r.cockpit.Board(context.Background(), aircraft, parked))
	t.Cleanup(func() { _ = r.cockpit.Leave(context.Background(), aircraft.FlightID, "test") })
	return decode[gateway.Connected](t, r.next(t, gateway.PresenceStream, event.TypePluginConnected))
}

// next reads the next envelope of a type off a stream, from the start.
func (r *rig) next(t *testing.T, stream string, want event.Type) event.Envelope {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, r.streams.EnsureGroup(ctx, stream, "test"))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		deliveries, err := r.streams.ReadNew(ctx, stream, "test", "t", 16, 100*time.Millisecond)
		require.NoError(t, err)
		for _, d := range deliveries {
			if d.Event.Type == want {
				return d.Event
			}
		}
	}
	t.Fatalf("no %s on %s", want, stream)
	return event.Envelope{}
}

var parked = func(time.Time) wire.TelemetrySnapshot {
	return wire.TelemetrySnapshot{LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, AltitudeFtMSL: 374, OnGround: true,
		COM1FreqMHz: 121.9, ActiveCOM: 1, TransponderCode: 1200}
}

var aircraft = aipilot.Aircraft{FlightID: "ai:1:1", Callsign: "ACA451", ICAOType: "BCS3", ModeS: 0xc0ffee}

func decode[T any](t *testing.T, envelope event.Envelope) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(envelope.Payload, &out))
	return out
}

// An AI aircraft announces itself and reports where it is on the streams a
// socket's aircraft does, so nothing downstream can tell the difference.
func TestABoardedAircraftIsConnectedAndReports(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	require.Error(t, r.cockpit.Board(ctx, aipilot.Aircraft{FlightID: "EGLL-1"}, parked), "not a flight this console flies")
	connected := r.board(t)
	assert.Equal(t, aircraft.FlightID, connected.FlightID)
	assert.NotZero(t, connected.Epoch)

	report := decode[gateway.TelemetryReport](t, r.next(t, gateway.TelemetryStream, event.TypePluginTelemetry))
	require.NotNil(t, report.State)
	assert.Equal(t, "ACA451", report.State.Callsign)
	assert.Equal(t, "BCS3", report.State.ICAOType)
	assert.Equal(t, 0xc0ffee, report.State.ModeS)
	assert.Equal(t, 121.9, report.State.COM1FreqMHz)

	_, err := r.own.Claim(ctx, aircraft.FlightID)
	assert.ErrorIs(t, err, gateway.ErrFlightOwned, "the cockpit holds the lease")
}

// A transmission is acknowledged after the time its words take to say, and
// what it instructed is handed on as elements.
func TestATransmissionIsHeardSaidOutAndAcknowledged(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	connected := r.board(t)

	text := "Air Canada four fifty one, taxi to runway two five via Alpha, hold short of runway one four."
	taxi := contract.Element{Kind: contract.ElementTaxi, Runway: "25", HoldShort: []string{"14"}}
	envelope, err := gateway.NewInstructionEnvelope("tx-1:egress", time.Now(), aircraft.FlightID, connected.Epoch,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 7, FrequencyHz: 121900000, Text: text},
		[]contract.Element{taxi})
	require.NoError(t, err)
	_, err = r.streams.Publish(ctx, gateway.EgressStream(aircraft.FlightID), envelope)
	require.NoError(t, err)

	assert.Equal(t, contract.SayingFor(text), <-r.slept, "the words are said out first")
	result := decode[gateway.DeliveryResult](t, r.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.Equal(t, uint64(7), result.Generation)
	assert.True(t, result.OK)
	assert.Equal(t, aipilot.AckBasis, result.AckBasis)
	heard := <-r.heard
	assert.Equal(t, []contract.Element{taxi}, heard.Elements)
	assert.Equal(t, contract.FrequencyHz(121900000), heard.FrequencyHz)
}

// A frame fenced to an older lease never played here, and says so.
func TestAFrameForAnOlderLeaseIsNotPlayed(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	connected := r.board(t)

	envelope, err := gateway.NewEgressEnvelope("tx-2:egress", time.Now(), aircraft.FlightID, connected.Epoch+5,
		&wire.ATCReply{Type: wire.TypeATCReply, Speak: true, Generation: 9, Text: "Air Canada four fifty one, roger."})
	require.NoError(t, err)
	_, err = r.streams.Publish(ctx, gateway.EgressStream(aircraft.FlightID), envelope)
	require.NoError(t, err)
	result := decode[gateway.DeliveryResult](t, r.next(t, gateway.DeliveryStream, event.TypeDeliveryResult))
	assert.Equal(t, uint64(9), result.Generation)
	assert.False(t, result.OK)
	select {
	case h := <-r.heard:
		t.Fatalf("heard a frame that never played: %+v", h)
	case <-time.After(100 * time.Millisecond):
	}
}

// Leaving ends the session for every position and gives the lease back.
func TestLeavingDisconnectsAndReleases(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	require.NoError(t, r.cockpit.Board(ctx, aircraft, parked))
	require.NoError(t, r.cockpit.Leave(ctx, aircraft.FlightID, "despawned"))
	gone := decode[gateway.Disconnected](t, r.next(t, gateway.PresenceStream, event.TypePluginDisconnected))
	assert.Equal(t, "despawned", gone.Reason)
	assert.Empty(t, r.cockpit.Aboard())
	_, err := r.own.Claim(ctx, aircraft.FlightID)
	assert.NoError(t, err, "the lease is free")
}

// Boarding twice is one flight.
func TestBoardingTwiceIsOneFlight(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { _ = r.cockpit.Board(ctx, aircraft, parked) })
	}
	wg.Wait()
	assert.Len(t, r.cockpit.Aboard(), 1)
	require.NoError(t, r.cockpit.Leave(ctx, aircraft.FlightID, "test"))
}

// The flight projection, which every controller's view of a flight comes
// from, sees an AI aircraft as a connected flight on the radio it is tuned
// to, exactly as it sees one with a socket.
func TestTheFlightProjectionSeesAnAIAircraftAsAFlight(t *testing.T) {
	ctx := t.Context()
	shared, own, streams := openConsole(t)
	store := redisstore.NewFlightStore(shared, 0)
	projector, err := flight.NewProjector(store, streams, flight.ProjectorConfig{Consumer: "console-a"}, nil)
	require.NoError(t, err)
	go func() { _ = projector.Run(ctx) }()

	cockpit, err := aipilot.NewCockpit(own, streams, aipilot.CockpitConfig{Consumer: "console-a", TelemetryEvery: 50 * time.Millisecond}, nil)
	require.NoError(t, err)
	require.NoError(t, cockpit.Board(ctx, aircraft, parked))
	t.Cleanup(func() { _ = cockpit.Leave(context.Background(), aircraft.FlightID, "test") })

	flights := flight.New(store, own, flight.FlightsConfig{})
	var record flight.Record
	require.Eventually(t, func() bool {
		got, found, err := flights.Get(ctx, aircraft.FlightID)
		record = got
		return err == nil && found && got.Connected && got.ActiveFrequencyHz != 0
	}, 5*time.Second, 50*time.Millisecond)
	assert.Equal(t, "ACA451", record.Callsign)
	assert.Equal(t, "BCS3", record.AircraftType)
	assert.Equal(t, contract.FrequencyHz(121900000), record.ActiveFrequencyHz)
	assert.True(t, record.Ownship.OnGround)
	assert.Equal(t, contract.LanguageEnglish, record.Language)
}
