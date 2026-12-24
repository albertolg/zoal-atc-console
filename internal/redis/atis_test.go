package redis_test

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
)

// Every console serving a field reads out one letter: the same one while the
// conditions stand, the next when they change, whoever notices first.
func TestAFieldsLetterMovesOnlyWithItsConditions(t *testing.T) {
	first, second := redisClients(t)
	a, b := redisstore.NewATISStore(first), redisstore.NewATISStore(second)
	letter := func(store *redisstore.ATISStore, facility, conditions string) string {
		t.Helper()
		letter, err := store.Letter(t.Context(), facility, conditions)
		require.NoError(t, err)
		return letter
	}

	assert.Equal(t, "A", letter(a, "CYOW", "wind 270"), "a field starts at Alpha")
	assert.Equal(t, "A", letter(b, " cyow ", "wind 270"), "the other console says the same")
	assert.Equal(t, "B", letter(b, "CYOW", "wind 280"))
	assert.Equal(t, "B", letter(a, "CYOW", "wind 280"), "one change moves it once, not once per console")
	assert.Equal(t, "A", letter(a, "CYYZ", "wind 280"), "another field has its own")
	assert.Equal(t, "C", letter(a, "CYOW", "wind 270"), "conditions back as they were are still new information")
}

func TestTheLetterAfterZuluIsAlpha(t *testing.T) {
	store := redisstore.NewATISStore(isolatedClient(t))
	var broadcast string
	for change := range 27 {
		letter, err := store.Letter(t.Context(), "CYOW", strconv.Itoa(change))
		require.NoError(t, err)
		broadcast += letter
	}
	assert.Equal(t, "ABCDEFGHIJKLMNOPQRSTUVWXYZA", broadcast)
}
