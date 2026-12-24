package transmission_test

import (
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
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// Into Ottawa ACA252's telemetry stopped for sixteen seconds while Ground's
// "readback correct" waited for the channel, and the reply was dropped as not
// on the frequency: the pilot never heard it. A pilot whose reports stop while
// tuned to the channel is paused, not gone, and the reply waits for them.
func TestAReplyWaitsForAPilotWhoseTelemetryPaused(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	const pilot = "ACA252"
	paused := flight.Record{ID: pilot, Connected: true, Epoch: 1, ActiveFrequencyHz: airtimeChannel,
		ObservedAt: now.Add(-20 * time.Second)}
	on := &aFrequency{records: []flight.Record{paused}}
	worker, err := transmission.NewWorker(on,
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "paused", Roles: []contract.Role{contract.RoleGround},
			Now:     func() time.Time { return now },
			Arbiter: redisstore.NewAirtimeStore(client, 0), Occupancy: redisstore.NewOccupancyStore(client),
			Hearings: redisstore.NewHearingStore(client)},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	decide := func(id, text string, at time.Time) {
		decided, err := event.New(id, event.TypeControllerOutcome, at, atcruntime.OutcomeEvent{
			InputEventID: id + ":input", Role: contract.RoleGround, FlightID: pilot, StationID: airtimeStation,
			Outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: id, Role: contract.RoleGround, StationID: airtimeStation, FrequencyHz: airtimeChannel,
				Category: contract.CategoryAdvisory, Text: text,
			}},
		})
		require.NoError(t, err)
		decided.FlightID, decided.StationID = pilot, airtimeStation
		require.NoError(t, worker.Process(ctx, atcruntime.ControllerOutcomeStream(contract.RoleGround), event.Delivery{Event: decided}))
	}
	require.NoError(t, streams.EnsureGroup(ctx, gateway.EgressStream(pilot), "paused-test"))
	sent := func() []gateway.Egress {
		deliveries, err := streams.ReadNew(ctx, gateway.EgressStream(pilot), "paused-test", "r", 16, 50*time.Millisecond)
		require.NoError(t, err)
		out := make([]gateway.Egress, len(deliveries))
		for i, delivery := range deliveries {
			require.NoError(t, json.Unmarshal(delivery.Event.Payload, &out[i]))
		}
		return out
	}

	decide("readback-correct", "Air Canada two five two, readback correct.", now)
	assert.Empty(t, sent(), "paused: nothing is said yet")

	on.records[0].ObservedAt = now
	decide("monitor", "Air Canada two five two, monitor tower.", now.Add(time.Second))
	resumed := sent()
	require.NotEmpty(t, resumed, "reports again: the reply that waited is said")
	assert.Contains(t, string(resumed[0].Frame), "readback correct")
}
