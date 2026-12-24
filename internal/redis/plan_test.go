package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// One plan per position, the newest replacing the last, and an empty one
// taking it away.
func TestPlansAreKeptPerPositionAndClearedWhenEmpty(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: redistest.Addr(), Prefix: redistest.Prefix(t)})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewPlanStore(client)
	ctx := t.Context()
	at := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	tod := func(due float64) contract.Plan {
		return contract.Plan{Marks: []contract.PlanMark{{Kind: "top_of_descent", Point: geo.At(45, -75), DueInNM: contract.Due(due)}}}
	}
	require.NoError(t, store.Keep(ctx, atcruntime.PlanRecord{Role: contract.RoleCenter, FlightID: "f", StationID: "CZUL_CTR", At: at, Plan: tod(40)}))
	require.NoError(t, store.Keep(ctx, atcruntime.PlanRecord{Role: contract.RoleCenter, FlightID: "f", StationID: "CZUL_CTR", At: at.Add(2 * time.Second), Plan: tod(38)}))
	require.NoError(t, store.Keep(ctx, atcruntime.PlanRecord{Role: contract.RoleApproach, FlightID: "f", StationID: "CYUL_APP", At: at, Plan: tod(90)}))

	kept, err := store.Plans(ctx, "f")
	require.NoError(t, err)
	require.Len(t, kept, 2)
	assert.Equal(t, contract.RoleCenter, kept[0].Role, "newest first")
	assert.Equal(t, 38.0, *kept[0].Plan.Marks[0].DueInNM)

	require.NoError(t, store.Keep(ctx, atcruntime.PlanRecord{Role: contract.RoleCenter, FlightID: "f", StationID: "CZUL_CTR", At: at.Add(4 * time.Second)}))
	kept, err = store.Plans(ctx, "f")
	require.NoError(t, err)
	require.Len(t, kept, 1)
	assert.Equal(t, contract.RoleApproach, kept[0].Role)
}
