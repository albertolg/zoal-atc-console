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
	channel "github.com/x-z7a/zoal-atc-console/internal/frequency"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

// A channel only the console's own aircraft are on is worked as fast as its
// controller decides: nobody is listening to the voice, so nothing waits for
// it to finish, and nothing marks the channel busy. A real pilot tuning in
// brings the pace back from the next transmission on.
func TestAChannelNoRealPilotCanHearIsWorkedAtDecisionSpeed(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Millisecond)
	client := sharedRedis(t)
	streams := redisstore.NewStreams(client)
	occupancy := redisstore.NewOccupancyStore(client)
	const addressee = flight.SimulatedPrefix + "JZA450"
	on := &aFrequency{records: []flight.Record{
		tunedIn(now, addressee, airtimeChannel), tunedIn(now, flight.SimulatedPrefix+"POE21", airtimeChannel),
	}}
	worker, err := transmission.NewWorker(on,
		redisstore.NewGenerationStore(client), redisstore.NewTransmissionLedgerStore(client, 0), streams,
		transmission.WorkerConfig{Consumer: "unheard", Roles: []contract.Role{contract.RoleGround},
			Now:     func() time.Time { return now },
			Arbiter: redisstore.NewAirtimeStore(client, 0), Occupancy: occupancy,
			Hearings: redisstore.NewHearingStore(client)},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	decide := func(id, text string) {
		stream := atcruntime.ControllerOutcomeStream(contract.RoleGround)
		decided, err := event.New(id, event.TypeControllerOutcome, now, atcruntime.OutcomeEvent{
			InputEventID: id + ":input", Role: contract.RoleGround, FlightID: addressee, StationID: airtimeStation,
			Outcome: contract.Outcome{Transmission: &contract.Transmission{
				ID: id, Role: contract.RoleGround, StationID: airtimeStation, FrequencyHz: airtimeChannel,
				Category: contract.CategoryInstruction, Text: text,
			}},
		})
		require.NoError(t, err)
		decided.FlightID, decided.StationID = addressee, airtimeStation
		require.NoError(t, worker.Process(ctx, stream, event.Delivery{Event: decided}))
	}
	require.NoError(t, streams.EnsureGroup(ctx, gateway.EgressStream(addressee), "unheard-test"))
	sent := func() []gateway.Egress {
		deliveries, err := streams.ReadNew(ctx, gateway.EgressStream(addressee), "unheard-test", "r", 16, 50*time.Millisecond)
		require.NoError(t, err)
		out := make([]gateway.Egress, len(deliveries))
		for i, delivery := range deliveries {
			require.NoError(t, json.Unmarshal(delivery.Event.Payload, &out[i]))
		}
		return out
	}

	decide("taxi-1", "Jazz four fifty, taxi via Alpha.")
	decide("taxi-2", "Jazz four fifty, give way to the Dash 8.")
	unheard := sent()
	require.Len(t, unheard, 2, "both said at once: nobody is listening to the first")
	assert.True(t, unheard[0].Unheard, "the AI cockpit acknowledges without waiting out the words")
	quiet, err := occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, now)
	require.NoError(t, err)
	assert.Equal(t, now, quiet, "the channel is not marked busy")

	on.records = append(on.records, tunedIn(now, "real-pilot", airtimeChannel))
	decide("taxi-3", "Jazz four fifty, hold short of runway three two.")
	decide("taxi-4", "Jazz four fifty, monitor tower.")
	heard := sent()
	require.Len(t, heard, 1, "with a real pilot listening the second waits for the first to be said")
	assert.False(t, heard[0].Unheard)
	quiet, err = occupancy.QuietFrom(ctx, airtimeChannel, channel.Site{}, now)
	require.NoError(t, err)
	assert.True(t, quiet.After(now), "and the channel is marked busy while it is")
}
