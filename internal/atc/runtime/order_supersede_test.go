package runtime_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Two consoles each hold two of one aircraft's position reports, alternately:
// the first holds 1 and 3, the second 2 and 4. Each decides its run as the
// newest and lets the older one go. If it lets it go only once its turn has
// come, the first waits for 2, which the second has not let go, and the
// second waits for 1, which the first has not: neither moves until the order
// wait gives up. On 2 December Ground at Minneapolis fell an hour behind that
// way, and a pilot's menu on its channel never came.
func TestTwoConsolesHoldingOneFlightsReportsAlternatelyDoNotWaitOnEachOther(t *testing.T) {
	stateClient, streamClient := redisClients(t)
	role := &recording{}
	registry, err := atcruntime.NewRegistry(role)
	require.NoError(t, err)
	host, err := atcruntime.NewHost(registry, atcruntime.NewRunner(redisstore.NewControllerStateStore(stateClient), atcruntime.RunnerConfig{}))
	require.NoError(t, err)
	streams := redisstore.NewStreams(streamClient)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream := atcruntime.ControllerInputStream(contract.RoleCenter)
	group := atcruntime.ControllerConsumerGroup(contract.RoleCenter)
	require.NoError(t, streams.EnsureGroup(ctx, stream, group))
	entries := map[int]string{}
	for n := 1; n <= 4; n++ {
		input := contract.Input{
			EventID: fmt.Sprintf("flight-1:world:%d", n), Kind: contract.InputWorldChanged,
			OccurredAt: time.Now().UTC(),
			Flight:     contract.FlightView{ID: "flight-1", Callsign: "ACA252"},
			Station:    contract.StationView{ID: "CZUL_CTR", Role: contract.RoleCenter},
			WorldEvent: &contract.WorldEvent{Kind: contract.WorldPositionReport},
		}
		envelope, err := atcruntime.NewControllerInputEnvelope(input)
		require.NoError(t, err)
		_, err = streams.Publish(ctx, stream, envelope)
		require.NoError(t, err)
		consumer := "console-1"
		if n%2 == 0 {
			consumer = "console-2"
		}
		read, err := streams.ReadNew(ctx, stream, group, consumer, 1, 10*time.Millisecond)
		require.NoError(t, err)
		require.Len(t, read, 1)
		entries[n] = read[0].EntryID
	}

	const claimIdle = 300 * time.Millisecond
	time.Sleep(claimIdle + 50*time.Millisecond)
	// The second console's reports are fresh, so the first claims only its own.
	_, err = streamClient.Raw().XClaim(ctx, &redisgo.XClaimArgs{
		Stream: streamClient.Key("stream", stream), Group: group, Consumer: "console-2",
		Messages: []string{entries[2], entries[4]},
	}).Result()
	require.NoError(t, err)

	start := func(consumer string) chan error {
		worker, err := atcruntime.NewWorker(host, streams, atcruntime.WorkerConfig{
			Role: contract.RoleCenter, Consumer: consumer, MaxInFlight: 2, OrderWait: 30 * time.Second,
			ReadBlock: 20 * time.Millisecond, BatchSize: 2, ClaimIdle: claimIdle,
		})
		require.NoError(t, err)
		done := make(chan error, 1)
		go func() { done <- worker.Run(ctx) }()
		return done
	}
	first := start("console-1")
	require.Eventually(t, func() bool {
		held, err := streamClient.Raw().XPendingExt(ctx, &redisgo.XPendingExtArgs{
			Stream: streamClient.Key("stream", stream), Group: group,
			Start: "-", End: "+", Count: 10, Consumer: "console-1",
		}).Result()
		if err != nil {
			return false
		}
		for _, entry := range held {
			if entry.ID == entries[3] && entry.Idle < claimIdle {
				return true
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "the first console claims its own reports")
	second := start("console-2")

	require.Eventually(t, func() bool {
		return pendingControllerInputs(streamClient, contract.RoleCenter) == 0
	}, 3*time.Second, 20*time.Millisecond, "the two consoles waited on each other's superseded reports")
	cancel()
	require.NoError(t, <-first)
	require.NoError(t, <-second)

	seen := role.seen()
	require.NotEmpty(t, seen)
	assert.Equal(t, "flight-1:world:4", seen[len(seen)-1], "the newest report is decided last")
}
