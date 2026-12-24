// Package redistest gives real-Redis tests an isolated key namespace.
package redistest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"regexp"
	"testing"
	"time"

	redisgo "github.com/redis/go-redis/v9"
)

func Addr() string {
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		return addr
	}
	// The tests' own Redis (make redis-test), never the console's on 6379: a
	// test run against the store pilots are flying on adds its load to it, and
	// on 17 November that store was full.
	return "127.0.0.1:6380"
}

var unsafeForKey = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// Prefix creates and verifies one isolated namespace, then removes every key
// in that namespace when the test ends.
func Prefix(t *testing.T) string {
	t.Helper()
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	prefix := "test:" + unsafeForKey.ReplaceAllString(t.Name(), "_") + ":" + hex.EncodeToString(buf)
	raw := redisgo.NewClient(&redisgo.Options{Addr: Addr()})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := raw.Ping(ctx).Err(); err != nil {
		_ = raw.Close()
		t.Fatalf("this suite needs its own Redis at %s: %v\n\nStart it with: make redis-test", Addr(), err)
	}
	t.Cleanup(func() {
		cleanup(raw, prefix)
		_ = raw.Close()
	})
	return prefix
}

func cleanup(raw *redisgo.Client, prefix string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var cursor uint64
	for {
		keys, next, err := raw.Scan(ctx, cursor, prefix+":*", 500).Result()
		if err != nil {
			return
		}
		if len(keys) > 0 {
			_ = raw.Del(ctx, keys...).Err()
		}
		if next == 0 {
			return
		}
		cursor = next
	}
}
