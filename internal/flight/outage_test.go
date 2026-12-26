package flight_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

var errDown = errors.New("shared state unreachable")

// reportAt is a position report from an aircraft tuned to groundChannel.
func reportAt(flightID string, at time.Time) gateway.TelemetryReport {
	return gateway.TelemetryReport{FlightID: flightID, ObservedAt: at,
		State: &wire.TelemetrySnapshot{LatitudeDeg: 45.32, LongitudeDeg: -75.67, COM1FreqMHz: 121.8, OnGround: true}}
}

// An entry that cannot be read is passed over on every stream the projection
// follows, and what comes after it is applied: one bad frame must not leave a
// console believing every aircraft is where it was before it.
func TestAnUnreadableEntryDoesNotHoldUpTheOnesBehindIt(t *testing.T) {
	projected, streams := projecting(t)
	at := time.Now().UTC().Truncate(time.Millisecond)
	unreadable := json.RawMessage(`["not", "an", "object"]`)
	noRadio := reportAt("no-radio", at)
	noRadio.State.COM1FreqMHz = -1

	publish(t, streams, gateway.PresenceStream, "p1", event.TypePluginConnected, unreadable)
	publish(t, streams, gateway.PresenceStream, "p2", event.TypePluginDisconnected, unreadable)
	publish(t, streams, gateway.PresenceStream, "p3", event.TypePluginConnected, gateway.Connected{
		FlightID: "flyer", InstallationID: "install-1", At: at})
	publish(t, streams, gateway.TelemetryStream, "t1", event.TypePluginTelemetry, unreadable)
	publish(t, streams, gateway.TelemetryStream, "t2", event.TypePluginTelemetry, gateway.TelemetryReport{FlightID: "no-state", ObservedAt: at})
	publish(t, streams, gateway.TelemetryStream, "t3", event.TypePluginTelemetry, noRadio)
	publish(t, streams, gateway.TelemetryStream, "t4", event.TypePluginTelemetry, reportAt("flyer", at))
	publish(t, streams, turn.CompletedStream, "c1", event.TypeTurnCompleted, unreadable)
	publish(t, streams, turn.CompletedStream, "c2", event.TypeTurnCompleted, turn.Completed{FlightID: "no-ordinal"})
	publish(t, streams, turn.CompletedStream, "c3", event.TypeTurnCompleted, turn.Completed{FlightID: "flyer", Ordinal: 4})

	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "flyer")
		return err == nil && found && record.InstallationID == "install-1" &&
			record.ActiveFrequencyHz == groundChannel && record.TurnsCaptured == 4
	}, 5*time.Second, 20*time.Millisecond)
	records, err := projected.List(t.Context())
	require.NoError(t, err)
	require.Len(t, records, 1, "and a report that says nothing usable makes no flight")
	assert.Equal(t, "flyer", records[0].ID)
}

// unacknowledging is a stream whose acknowledgements do not arrive.
type unacknowledging struct{ *redisstore.Streams }

func (u *unacknowledging) Ack(context.Context, string, string, ...string) error { return errDown }

// forgetful is a store of trails that cannot be written.
type forgetful struct{}

func (f *forgetful) Extend(context.Context, string, flight.TrailPoint) error { return errDown }
func (f *forgetful) Forget(context.Context, string) error                    { return errDown }

func projectingOver(t *testing.T, wrap func(*redisstore.Streams) event.Stream, trails flight.Trails) (*flight.Projector, *redisstore.FlightStore, *redisstore.Streams) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	projected, streams := redisstore.NewFlightStore(client, 0), redisstore.NewStreams(client)
	projector, err := flight.NewProjector(projected, wrap(streams),
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 20 * time.Millisecond, Trails: trails},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	return projector, projected, streams
}

// A projection that cannot acknowledge what it applied stops and says why, so
// it is started again; carrying on, it would leave every entry to be claimed
// and applied a second time without anybody knowing.
func TestAProjectionThatCannotAcknowledgeStops(t *testing.T) {
	projector, _, streams := projectingOver(t,
		func(streams *redisstore.Streams) event.Stream { return &unacknowledging{Streams: streams} }, nil)
	publish(t, streams, gateway.TelemetryStream, "t1", event.TypePluginTelemetry, reportAt("flyer", time.Now().UTC()))

	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	assert.ErrorIs(t, projector.Run(ctx), errDown)
}

// The trail is a picture for an operator. One that cannot be drawn costs a dot
// on a map and never the position a controller works from.
func TestATrailThatCannotBeKeptCostsNoPosition(t *testing.T) {
	projector, projected, streams := projectingOver(t,
		func(streams *redisstore.Streams) event.Stream { return streams }, &forgetful{})
	go func() { _ = projector.Run(t.Context()) }()
	publish(t, streams, gateway.TelemetryStream, "t1", event.TypePluginTelemetry, reportAt("flyer", time.Now().UTC()))

	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "flyer")
		return err == nil && found && record.ActiveFrequencyHz == groundChannel
	}, 5*time.Second, 20*time.Millisecond)
}

// unreadable is a flight store nothing can be read from.
type unreadable struct{ *redisstore.FlightStore }

func (u *unreadable) Load(context.Context, string) (flight.Record, bool, error) {
	return flight.Record{}, false, errDown
}
func (u *unreadable) List(context.Context) ([]flight.Record, error) { return nil, errDown }

// A store that cannot be read is a failure and not an empty sky: a caller told
// there is nobody there would work the runway as if there were not.
func TestAStoreThatCannotBeReadIsNotAnEmptySky(t *testing.T) {
	flights := flight.New(&unreadable{}, &lease{held: true}, flight.FlightsConfig{})
	_, _, err := flights.Get(t.Context(), "N172SP")
	require.ErrorIs(t, err, errDown)
	_, err = flights.List(t.Context())
	require.ErrorIs(t, err, errDown)
}

// unknownHolders is an ownership whose leases cannot be read.
type unknownHolders struct{ lease }

func (*unknownHolders) Holders(context.Context, []string) (map[string]flight.Holding, error) {
	return nil, errDown
}

// Leases that cannot be read are a failure too, and not a list of flights that
// have all gone: what is said to one would count as heard by nobody.
func TestLeasesThatCannotBeReadAreNotEverybodyGone(t *testing.T) {
	projected := store(t)
	require.NoError(t, projected.Opened(t.Context(), "N172SP", "install-1", 0, time.Now()))
	_, err := flight.New(projected, &unknownHolders{}, flight.FlightsConfig{}).List(t.Context())
	require.ErrorIs(t, err, errDown)
}

// A plan that cannot be read, or names nothing, costs the filed callsign and
// never the flight: it is worked under the simulator's.
func TestAPlanThatCannotNameAFlightLeavesTheSimulatorsCallsign(t *testing.T) {
	projected := store(t)
	require.NoError(t, projected.Observe(t.Context(), flight.Observation{
		FlightID: "N172SP", Callsign: "N172SP", ObservedAt: time.Now(), ActiveFrequencyHz: groundChannel,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67},
	}))
	for name, filed := range map[string]flight.FiledFunc{
		"unreadable": func(context.Context, string) (string, bool, error) { return "ACA123", true, errDown },
		"blank":      func(context.Context, string) (string, bool, error) { return "  ", true, nil },
	} {
		t.Run(name, func(t *testing.T) {
			record, found, err := flight.New(projected, &lease{held: true}, flight.FlightsConfig{Filed: filed}).Get(t.Context(), "N172SP")
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, "N172SP", record.Callsign)
		})
	}
}
