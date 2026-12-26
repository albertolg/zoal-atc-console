package flight_test

import (
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The projection keeps where each flight has been as well as where it is, and
// a pilot pressing "new flight" starts a new line.
func TestTheProjectionKeepsATrailUntilTheSessionEnds(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	streams := redisstore.NewStreams(client)
	trails := redisstore.NewTrailStore(client, time.Second)
	projector, err := flight.NewProjector(redisstore.NewFlightStore(client, 0), streams,
		flight.ProjectorConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond, Trails: trails},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	go func() { _ = projector.Run(t.Context()) }()

	start := time.Now().UTC()
	for i := range 3 {
		publish(t, streams, gateway.TelemetryStream, fmt.Sprintf("tel%d", i), event.TypePluginTelemetry, gateway.TelemetryReport{
			FlightID: "flyer", ObservedAt: start.Add(time.Duration(i) * 2 * time.Second),
			State: &wire.TelemetrySnapshot{LatitudeDeg: 45.3 + float64(i)/100, LongitudeDeg: -75.7, AltitudeFtMSL: 1000, COM1FreqMHz: 118.8},
		})
		// One at a time, as they are flown: reports that wait together are one.
		require.Eventually(t, func() bool {
			trail, err := trails.Trail(t.Context(), "flyer")
			return err == nil && len(trail) == i+1
		}, 5*time.Second, 20*time.Millisecond)
	}

	publish(t, streams, flight.SessionEndedStream, "ended", event.TypeFlightSessionEnded,
		flight.SessionEnded{FlightID: "flyer", At: time.Now().UTC()})
	require.Eventually(t, func() bool {
		trail, err := trails.Trail(t.Context(), "flyer")
		return err == nil && len(trail) == 0
	}, 5*time.Second, 20*time.Millisecond)
}
