package flight_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// Two consoles take turns at one flight's reports, and its connection and its
// turns come on streams of their own. Whatever order they are written in, the
// record ends with the last of each.
func TestTwoConsolesWritingOneFlightLoseNothing(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	projected, streams := redisstore.NewFlightStore(client, 0), redisstore.NewStreams(client)
	const flights, reports = 6, 30
	start := time.Now().UTC().Truncate(time.Millisecond)
	for f := range flights {
		id := fmt.Sprintf("flight-%d", f)
		publish(t, streams, gateway.PresenceStream, id+"-c", event.TypePluginConnected, gateway.Connected{
			Identity:     gateway.Identity{FlightID: id, InstallationID: "desk-" + id, Epoch: 1},
			Capabilities: []string{wire.CapabilityLocalSTT}, At: start,
		})
	}
	for n := range reports {
		for f := range flights {
			id := fmt.Sprintf("flight-%d", f)
			publish(t, streams, gateway.TelemetryStream, fmt.Sprintf("%s-%d", id, n), event.TypePluginTelemetry, gateway.TelemetryReport{
				FlightID: id, ObservedAt: start.Add(time.Duration(n) * time.Second),
				State: &wire.TelemetrySnapshot{LatitudeDeg: 45.3, LongitudeDeg: -75.7, AltitudeFtMSL: float64(1000 + n), COM1FreqMHz: 118.8},
			})
			publish(t, streams, turn.CompletedStream, fmt.Sprintf("%s-turn-%d", id, n), event.TypeTurnCompleted, turn.Completed{
				TurnID: fmt.Sprint(n), Source: turn.SourceAircraft, FlightID: id, Ordinal: uint64(n + 1), CompletedAt: start,
				Transcript: turn.Transcript{Text: "radio check", Confidence: 0.9, Provider: "aircraft", Model: "m"},
			})
		}
	}
	for _, consumer := range []string{"console-a", "console-b"} {
		projector, err := flight.NewProjector(projected, streams,
			flight.ProjectorConfig{Consumer: consumer, BatchSize: 3, ReadBlock: 20 * time.Millisecond},
			slog.New(slog.NewTextHandler(io.Discard, nil)))
		require.NoError(t, err)
		go func() { _ = projector.Run(t.Context()) }()
	}

	require.Eventually(t, func() bool {
		for f := range flights {
			id := fmt.Sprintf("flight-%d", f)
			record, found, err := projected.Load(t.Context(), id)
			if err != nil || !found || record.Ownship.AltitudeFtMSL != 1000+reports-1 ||
				record.TurnsCaptured != reports || record.InstallationID != "desk-"+id || !record.Can(wire.CapabilityLocalSTT) {
				return false
			}
		}
		return true
	}, 5*time.Second, 20*time.Millisecond)
}

// heldStore keeps the first position waiting until the test lets it through.
type heldStore struct {
	flight.Store
	started  chan struct{}
	release  chan struct{}
	observed atomic.Int32
}

func (h *heldStore) Observe(ctx context.Context, observation flight.Observation) error {
	if h.observed.Add(1) == 1 {
		close(h.started)
		<-h.release
	}
	return h.Store.Observe(ctx, observation)
}

// A projection that has fallen behind on a flight catches up in one write.
func TestReportsThatWaitedAreTakenInAsTheNewestOfThem(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	projected, streams := redisstore.NewFlightStore(client, 0), redisstore.NewStreams(client)
	held := &heldStore{Store: projected, started: make(chan struct{}), release: make(chan struct{})}
	projector, err := flight.NewProjector(held, streams,
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 20 * time.Millisecond},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	go func() { _ = projector.Run(t.Context()) }()

	start := time.Now().UTC().Truncate(time.Millisecond)
	report := func(n int) {
		publish(t, streams, gateway.TelemetryStream, fmt.Sprint("report-", n), event.TypePluginTelemetry, gateway.TelemetryReport{
			FlightID: "flyer", ObservedAt: start.Add(time.Duration(n) * time.Second),
			State: &wire.TelemetrySnapshot{LatitudeDeg: 45.3, LongitudeDeg: -75.7, AltitudeFtMSL: float64(1000 + n), COM1FreqMHz: 118.8},
		})
	}
	report(0)
	<-held.started
	for n := 1; n <= 10; n++ {
		report(n)
	}
	require.Eventually(t, func() bool {
		groups, err := client.Raw().XInfoGroups(t.Context(), client.Key("stream", gateway.TelemetryStream)).Result()
		return err == nil && len(groups) == 1 && groups[0].Lag == 0
	}, 5*time.Second, 10*time.Millisecond, "the rest were read")
	time.Sleep(50 * time.Millisecond)
	close(held.release)

	require.Eventually(t, func() bool {
		record, found, err := projected.Load(t.Context(), "flyer")
		return err == nil && found && record.Ownship.AltitudeFtMSL == 1010
	}, 5*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(2), held.observed.Load())
}
