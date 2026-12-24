package guidance_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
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
