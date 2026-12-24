package redis_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/panel/conversation"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

// A long-haul flight is still talking to the facility well past twelve hours,
// and its chat window must not empty in the air.
func TestAConversationOutlivesALongHaulFlight(t *testing.T) {
	client, err := redisstore.Open(t.Context(), redisstore.Config{
		Addr: redistest.Addr(), Prefix: redistest.Prefix(t),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	store := redisstore.NewConversationStore(client, 0)

	require.NoError(t, store.Append(t.Context(), "flight-1", "line-1", conversation.Entry{
		Kind: "atc", Text: "AC21, radar contact.", At: time.Now(),
	}))

	left, err := client.Raw().PTTL(t.Context(), client.Key("conversation", "flight-1")).Result()
	require.NoError(t, err)
	assert.Greater(t, left, 20*time.Hour)
}
