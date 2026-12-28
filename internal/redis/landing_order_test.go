package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// Two positions that read the same order: the second to record is refused, and reads
// what the first recorded. On a server, and on the one a standalone console runs.
func TestALandingOrderIsRecordedOnceAtEachRevision(t *testing.T) {
	for name, addr := range map[string]string{"server": redistest.Addr(), "standalone": ""} {
		t.Run(name, func(t *testing.T) {
			client, err := redisstore.Open(t.Context(), redisstore.Config{Addr: addr, Prefix: redistest.Prefix(t)})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })
			store := redisstore.NewLandingOrderStore(client)

			places, revision, err := store.Landing(t.Context(), "kord")
			require.NoError(t, err)
			assert.Empty(t, places)
			assert.Zero(t, revision)

			at := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
			line := func(flight string) contract.LandingPlace {
				return contract.LandingPlace{FlightID: flight, Runway: "27C", StationID: "KORD_APP_1", Cleared: true, At: at, Until: at.Add(time.Minute)}
			}
			won, err := store.RecordLanding(t.Context(), "KORD", 0, []contract.LandingPlace{line("a")})
			require.NoError(t, err)
			assert.True(t, won)
			won, err = store.RecordLanding(t.Context(), "KORD", 0, []contract.LandingPlace{line("b")})
			require.NoError(t, err)
			assert.False(t, won, "decided without having seen the first")

			places, revision, err = store.Landing(t.Context(), "KORD")
			require.NoError(t, err)
			assert.Equal(t, int64(1), revision)
			require.Len(t, places, 1)
			assert.Equal(t, "a", places[0].FlightID)
			assert.True(t, places[0].Cleared)
			assert.True(t, places[0].Until.Equal(at.Add(time.Minute)))

			won, err = store.RecordLanding(t.Context(), "KORD", 1, nil)
			require.NoError(t, err)
			assert.True(t, won)
			places, _, err = store.Landing(t.Context(), "KORD")
			require.NoError(t, err)
			assert.Empty(t, places)

			_, err = store.RecordLanding(t.Context(), "KORD", 2, []contract.LandingPlace{{FlightID: "a", Runway: "27C", At: at}})
			assert.Error(t, err, "a line that never lapses")
		})
	}
}
