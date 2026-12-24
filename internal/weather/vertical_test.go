package weather_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// The whole leg the client was already feeding and the console was dropping:
// a real-weather file arrives over a connection, is published, projected, and
// read back as the observation a controller would use.
func TestAReportFromAnAircraftBecomesTheAirportsWeather(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	client, err := redisstore.Open(ctx, redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	streams := redisstore.NewStreams(client)
	store := redisstore.NewWeatherStore(client, 0)
	worker, err := weather.NewWorker(store, streams,
		weather.WorkerConfig{Consumer: "test", ReadBlock: 50 * time.Millisecond}, quiet())
	require.NoError(t, err)
	require.NoError(t, streams.EnsureGroup(ctx, gateway.WeatherStream, weather.ConsumerGroup))

	report := gateway.WeatherReport{
		Identity:   gateway.Identity{FlightID: "flight-1"},
		ReportedAt: time.Date(2026, 8, 27, 18, 5, 0, 0, time.UTC),
		Text: `2026/08/27 18:00
CYOW 271800Z 20014KT 15SM SCT015 BKN030 23/20 A2981 RMK SC4SC1

2026/08/27 18:00
CYYZ 271800Z 26013G20KT 15SM SCT035 BKN060 25/16 A2987
`,
	}
	envelope, err := event.New("weather-1", event.TypeWeatherReported, report.ReportedAt, report)
	require.NoError(t, err)
	_, err = streams.Publish(ctx, gateway.WeatherStream, envelope)
	require.NoError(t, err)

	go func() { _ = worker.Run(ctx) }()

	var observed bool
	for range 100 {
		ottawa, found, err := store.Observed(ctx, "CYOW")
		require.NoError(t, err)
		if found {
			assert.Equal(t, 200, ottawa.Wind.DirectionDeg)
			assert.Equal(t, 14, ottawa.Wind.SpeedKts)
			assert.Equal(t, 3000, ottawa.CeilingFtAGL())
			assert.InDelta(t, 29.81, ottawa.AltimeterInHg, 0.001)
			observed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.True(t, observed, "the report never reached the store")

	// One file carries every station, so a second airport arrives with it.
	toronto, found, err := store.Observed(ctx, "CYYZ")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 20, toronto.Wind.GustKts)
}

// The whole file every ten minutes from every aircraft is the normal case.
func TestTheSameFileArrivingAgainChangesNothing(t *testing.T) {
	store := weatherStoreFor(t)
	observations := weather.ParseBundle(`2026/08/27 18:00
CYOW 271800Z 20014KT 15SM BKN030 23/20 A2981
`, time.Date(2026, 8, 27, 18, 5, 0, 0, time.UTC))
	require.Len(t, observations, 1)

	first, err := store.Record(t.Context(), observations[0])
	require.NoError(t, err)
	assert.True(t, first)
	again, err := store.Record(t.Context(), observations[0])
	require.NoError(t, err)
	assert.False(t, again, "a repeat is not newer, and that is the common case")
}

func weatherStoreFor(t *testing.T) *redisstore.WeatherStore {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewWeatherStore(client, 0)
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
