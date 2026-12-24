package redis_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// What one entry of each stream weighs, measured on the live Redis on 17
// November 2026, when the 100,000-entry cap had filled 4 GB: MEMORY USAGE over
// XLEN, in KB. A stream not listed weighed at most 2.1 KB an entry.
var measuredKB = map[string]float64{
	"plugin-weather":   480.9,
	"plugin-telemetry": 4.9,
	// Measured again under a busy field's traffic, CYYZ load runs of 27
	// November (#1124): the heavier of the two runs, MEMORY USAGE over XLEN.
	"controller-input-tower":       16.0,
	"controller-input-approach":    15.6,
	"controller-input-departure":   14.5,
	"controller-input-ground":      16.8,
	"controller-input-delivery":    16.9,
	"controller-input-center":      16.0,
	"controller-input-oceanic":     1.5,
	"controller-outcome-center":    0.7,
	"controller-outcome-tower":     0.7,
	"controller-outcome-approach":  0.7,
	"controller-outcome-departure": 0.7,
	"controller-outcome-ground":    0.7,
	"controller-outcome-delivery":  0.7,
	"controller-outcome-oceanic":   0.7,
	// Every role's outcome again, as it went on the air.
	"transmission-aired":   0.7,
	"event-flow":           2.1,
	"world-track-changed":  0.4,
	"plugin-panel":         0.7,
	"stt-completed":        2.1,
	"plugin-presence":      0.6,
	"model-calls":          0.7,
	"delivery-result":      0.7,
	"flight-session-ended": 1.3,
	// Not measured: written after 17 November. A menu of eight items with
	// their sentences, and a request carrying the radio fact.
	"controller-menu": 3.0,
	"menu-requested":  0.7,
	// Not measured: written after 27 November. A taxi route of thirty points
	// with their nodes, and the empty guidance that takes one down.
	"controller-guidance": 3.0,
}

// The streams the console keeps, full to their caps, fit in a budget well
// inside the Redis they share with everything else. Per-flight egress streams
// expire with their flight and are counted as a handful.
func TestStreamCapsFitTheMemoryBudget(t *testing.T) {
	const budgetMB = 1024.0
	total := 0.0
	for stream, kb := range measuredKB {
		total += float64(redisstore.StreamCap(stream)) * kb / 1024
		if strings.HasPrefix(stream, "controller-input-") {
			// The real pilots' stream beside it carries the same inputs.
			total += float64(redisstore.StreamCap(stream+"-pilot")) * kb / 1024
		}
	}
	total += 5 * float64(redisstore.StreamCap("plugin-egress-flight")) * 0.6 / 1024
	// The fleet the console flies around one pilot (fleetCap in internal/fleet), each egress
	// stream at its cap: 1.5 KB a frame at Toronto on 27 November.
	total += 60 * float64(redisstore.StreamCap("plugin-egress-"+flight.SimulatedPrefix+"tt:1:20261127")) * 1.5 / 1024
	t.Logf("every stream at its cap: %.0f MB", total)
	assert.Less(t, total, budgetMB)

	assert.Equal(t, int64(500), redisstore.StreamCap("plugin-egress-"+flight.SimulatedPrefix+"tt:1:20261127"),
		"an aircraft the console flies acknowledges its egress at once")
	assert.Equal(t, int64(20_000), redisstore.StreamCap("plugin-egress-real-test-pilot"),
		"a real pilot's egress outlasts a dropped socket")

	assert.Equal(t, int64(50), redisstore.StreamCap("plugin-weather"), "eight hours of weather at one file every ten minutes")
	assert.Equal(t, int64(3_000), redisstore.StreamCap("controller-input-center"))
	assert.Equal(t, int64(2_000), redisstore.StreamCap("controller-input-center-pilot"))
	assert.Equal(t, int64(20_000), redisstore.StreamCap("plugin-telemetry"))
}

func capStreams(t *testing.T) (*redisstore.Streams, *redisstore.Client) {
	t.Helper()
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return redisstore.NewStreams(client), client
}

// A stream is trimmed to its own cap, not to everyone's.
func TestAStreamIsTrimmedToItsOwnCap(t *testing.T) {
	streams, client := capStreams(t)
	for i := range 400 {
		envelope, err := event.New("weather-"+strings.Repeat("x", i%3)+time.Now().Format("150405.000000000"),
			event.TypeWeatherReported, time.Now(), map[string]string{"file": "METAR"})
		require.NoError(t, err)
		_, err = streams.Publish(t.Context(), "plugin-weather", envelope)
		require.NoError(t, err)
	}
	length, err := client.Raw().XLen(t.Context(), client.Key("stream", "plugin-weather")).Result()
	require.NoError(t, err)
	// Approximate trimming removes whole macro-nodes, so the stream sits a
	// little above its cap, never anywhere near the 400 published.
	assert.Less(t, length, int64(250))
}

// The journal keeps a large envelope by its identity and size, not its body.
func TestTheJournalKeepsALargeEnvelopeWithoutItsBody(t *testing.T) {
	streams, _ := capStreams(t)
	envelope, err := event.New("weather-1", event.TypeWeatherReported, time.Now(),
		map[string]string{"file": strings.Repeat("METAR ", 20_000)})
	require.NoError(t, err)
	envelope.CorrelationID = "turn-9"
	_, err = streams.Publish(t.Context(), "plugin-weather", envelope)
	require.NoError(t, err)

	records, err := streams.RecentFlow(t.Context(), 5)
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.Equal(t, "weather-1", records[0].Event.ID)
	assert.Equal(t, "turn-9", records[0].Event.CorrelationID, "a trace still finds it")
	var payload map[string]int
	require.NoError(t, json.Unmarshal(records[0].Event.Payload, &payload))
	assert.Greater(t, payload["omitted_bytes"], 100_000)
}
