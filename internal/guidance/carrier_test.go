package guidance_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/guidance"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

type flights map[string]flight.Record

func (f flights) Get(_ context.Context, id string) (flight.Record, bool, error) {
	record, found := f[id]
	return record, found, nil
}

func streams(t *testing.T) *redisstore.Streams {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStreams(client)
}

func lit() atcruntime.GuidanceEvent {
	return atcruntime.GuidanceEvent{
		Role: contract.RoleGround, FlightID: "flight-1", StationID: "CYOW_GND", StateVersion: 7,
		At: time.Now().UTC(),
		Guidance: contract.Guidance{
			ID: "tx-1", Airport: "CYOW", Scenery: "Global Airports",
			Points: []contract.GuidancePoint{
				{Point: geo.At(45.3225, -75.6692), Node: "12"},
				{Point: geo.At(45.3230, -75.6680), Node: "40", HoldShort: "14"},
			},
			Taxiways: []string{"A", "B"}, Destination: "14", DestinationRunway: true,
		},
	}
}

func carry(t *testing.T, s *redisstore.Streams, f flights, g atcruntime.GuidanceEvent) []event.Delivery {
	t.Helper()
	carrier, err := guidance.NewCarrier(s, f, guidance.CarrierConfig{Consumer: "test"},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	envelope, err := event.New("in-1:guidance", event.TypeControllerGuidance, time.Now().UTC(), g)
	require.NoError(t, err)
	require.NoError(t, carrier.Process(t.Context(), event.Delivery{EntryID: "1-0", Event: envelope}))
	entries, err := s.Tail(t.Context(), gateway.EgressStream(g.FlightID), 10)
	require.NoError(t, err)
	return entries
}

func frameOf(t *testing.T, entry event.Delivery) (*wire.TaxiRoute, []byte) {
	t.Helper()
	var out gateway.Egress
	require.NoError(t, json.Unmarshal(entry.Event.Payload, &out))
	frame, err := wire.DecodeToAircraft(out.Frame)
	require.NoError(t, err)
	route, ok := frame.(*wire.TaxiRoute)
	require.True(t, ok, "expected a taxi_route, got %T", frame)
	return route, out.Frame
}

// A cockpit that lights routes is sent the route, flat where the client's key
// search reads it and with the points last among the numbers.
func TestARouteIsSentToACockpitThatLightsIt(t *testing.T) {
	s := streams(t)
	entries := carry(t, s, flights{"flight-1": {Capabilities: []string{wire.CapabilityTaxiRoute}}}, lit())
	require.Len(t, entries, 1)
	route, raw := frameOf(t, entries[0])
	assert.JSONEq(t, `{"type":"taxi_route","rev":7,"station":"CYOW_GND","route_id":"tx-1","airport":"CYOW",
		"destination_runway":true,
		"points":[{"lat_deg":45.3225,"lon_deg":-75.6692},{"lat_deg":45.323,"lon_deg":-75.668,"hold_short":"14"}],
		"taxiways":["A","B"],"destination":"14","scenery":"Global Airports"}`, string(raw))
	assert.Equal(t, `{"type":"taxi_route",`, string(raw[:len(`{"type":"taxi_route",`)]), "type leads")
	assert.Len(t, route.Points, 2)
}

// Nothing lit is still sent: it is how the lights the station lit go out.
func TestEmptyGuidanceTakesTheLightsDown(t *testing.T) {
	s := streams(t)
	dark := lit()
	dark.Guidance = contract.Guidance{}
	entries := carry(t, s, flights{"flight-1": {Capabilities: []string{wire.CapabilityTaxiRoute}}}, dark)
	require.Len(t, entries, 1)
	_, raw := frameOf(t, entries[0])
	assert.JSONEq(t, `{"type":"taxi_route","rev":7,"station":"CYOW_GND","route_id":"","airport":"",
		"destination_runway":false,"points":[],"taxiways":[],"destination":"","scenery":""}`, string(raw))
}

// A cockpit that did not ask, which is every aircraft the console flies, is
// sent nothing.
func TestACockpitThatDoesNotLightRoutesIsSentNothing(t *testing.T) {
	s := streams(t)
	assert.Empty(t, carry(t, s, flights{"flight-1": {Capabilities: []string{wire.CapabilityTraffic}}}, lit()))
	assert.Empty(t, carry(t, s, flights{}, lit()))
}

func capable() flights {
	return flights{"flight-1": {Capabilities: []string{wire.CapabilityTaxiRoute}}}
}

// ledger remembers what was sent and acknowledged, and refuses to send while
// down.
type ledger struct {
	event.Stream
	down  error
	sent  []event.Envelope
	acked []string
}

func (l *ledger) Publish(_ context.Context, _ string, envelope event.Envelope) (string, error) {
	if l.down != nil {
		return "", l.down
	}
	l.sent = append(l.sent, envelope)
	return "1-0", nil
}

func (l *ledger) Ack(_ context.Context, _, _ string, entries ...string) error {
	l.acked = append(l.acked, entries...)
	return nil
}

type lost struct{ err error }

func (l *lost) Get(context.Context, string) (flight.Record, bool, error) {
	return flight.Record{}, false, l.err
}

func process(t *testing.T, stream event.Stream, f guidance.Flights, envelope event.Envelope) error {
	t.Helper()
	carrier, err := guidance.NewCarrier(stream, f, guidance.CarrierConfig{Consumer: "test"},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return carrier.Process(t.Context(), event.Delivery{EntryID: "7-0", Event: envelope})
}

func guidanceEnvelope(t *testing.T, g atcruntime.GuidanceEvent) event.Envelope {
	t.Helper()
	envelope, err := event.New("in-1:guidance", event.TypeControllerGuidance, time.Now().UTC(), g)
	require.NoError(t, err)
	return envelope
}

// A route that could not be sent stays on the stream, or the pilot taxis in the
// dark with nothing left to try again.
func TestARouteThatCouldNotBeSentIsLeftToBeRetried(t *testing.T) {
	down := errors.New("redis is away")

	t.Run("the flight cannot be read", func(t *testing.T) {
		stream := &ledger{}
		require.ErrorIs(t, process(t, stream, &lost{err: down}, guidanceEnvelope(t, lit())), down)
		assert.Empty(t, stream.sent)
		assert.Empty(t, stream.acked)
	})
	t.Run("the cockpit's stream refuses it", func(t *testing.T) {
		stream := &ledger{down: down}
		require.ErrorIs(t, process(t, stream, capable(), guidanceEnvelope(t, lit())), down)
		assert.Empty(t, stream.acked)
	})
}

// The same guidance handled again is the same event, so what reads the egress
// can tell it from a second route. A later state of the station is not.
func TestGuidanceCarriedAgainKeepsItsEventID(t *testing.T) {
	stream := &ledger{}
	envelope := guidanceEnvelope(t, lit())
	require.NoError(t, process(t, stream, capable(), envelope))
	require.NoError(t, process(t, stream, capable(), envelope))
	later := lit()
	later.StateVersion++
	require.NoError(t, process(t, stream, capable(), guidanceEnvelope(t, later)))

	require.Len(t, stream.sent, 3)
	assert.Equal(t, stream.sent[0].ID, stream.sent[1].ID)
	assert.NotEqual(t, stream.sent[0].ID, stream.sent[2].ID)
	assert.Equal(t, envelope.ID, stream.sent[0].CausationID)
}

// What can never be sent is acknowledged, or it would stop every route behind
// it.
func TestGuidanceThatCanNeverBeSentDoesNotBlockTheStream(t *testing.T) {
	foreign := guidanceEnvelope(t, lit())
	foreign.Type = event.TypeWeatherReported
	malformed := guidanceEnvelope(t, lit())
	malformed.Payload = json.RawMessage(`{"flight_id":7}`)
	nobody := lit()
	nobody.FlightID = ""
	oversized := lit()
	oversized.Guidance.Scenery = strings.Repeat("x", gateway.MaxFrameToAircraft)

	for name, envelope := range map[string]event.Envelope{
		"another kind of event":          foreign,
		"a payload that is not guidance": malformed,
		"guidance for no flight":         guidanceEnvelope(t, nobody),
		"a frame too big for the client": guidanceEnvelope(t, oversized),
	} {
		t.Run(name, func(t *testing.T) {
			stream := &ledger{}
			require.NoError(t, process(t, stream, capable(), envelope))
			assert.Empty(t, stream.sent)
			assert.Equal(t, []string{"7-0"}, stream.acked)
		})
	}
}

// A record from before positions names no station. The role stands in, so the
// frame that puts the lights out matches the one that lit them.
func TestGuidanceWithNoStationIsNamedForItsRole(t *testing.T) {
	roleWide := lit()
	roleWide.StationID = ""
	assert.Equal(t, string(contract.RoleGround), guidance.Frame(roleWide).Station)
	roleWide.Guidance = contract.Guidance{}
	assert.Equal(t, string(contract.RoleGround), guidance.Frame(roleWide).Station)
}

func TestARunningCarrierSendsWhatAControllerPublishes(t *testing.T) {
	s := streams(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	carrier, err := guidance.NewCarrier(s, capable(), guidance.CarrierConfig{
		Consumer: "test", Pace: event.Pace{ReadBlock: 20 * time.Millisecond},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	require.NoError(t, s.EnsureGroup(ctx, atcruntime.ControllerGuidanceStream, guidance.CarrierGroup))
	_, err = s.Publish(ctx, atcruntime.ControllerGuidanceStream, guidanceEnvelope(t, lit()))
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- carrier.Run(ctx) }()
	var entries []event.Delivery
	require.Eventually(t, func() bool {
		entries, err = s.Tail(t.Context(), gateway.EgressStream("flight-1"), 10)
		return err == nil && len(entries) > 0
	}, 10*time.Second, 10*time.Millisecond)
	route, _ := frameOf(t, entries[0])
	assert.Equal(t, "tx-1", route.RouteID)

	stop()
	select {
	case err := <-done:
		assert.NoError(t, err, "a console stopping is not a failure")
	case <-time.After(10 * time.Second):
		t.Fatal("the carrier did not stop with its context")
	}
}

func TestACarrierMissingAPortIsRefused(t *testing.T) {
	config := guidance.CarrierConfig{Consumer: "test"}
	for name, build := range map[string]func() (*guidance.Carrier, error){
		"stream":  func() (*guidance.Carrier, error) { return guidance.NewCarrier(nil, capable(), config, nil) },
		"flights": func() (*guidance.Carrier, error) { return guidance.NewCarrier(&ledger{}, nil, config, nil) },
		"consumer": func() (*guidance.Carrier, error) {
			return guidance.NewCarrier(&ledger{}, capable(), guidance.CarrierConfig{Consumer: " "}, nil)
		},
	} {
		carrier, err := build()
		require.Error(t, err, name)
		assert.Nil(t, carrier, name)
	}
}
