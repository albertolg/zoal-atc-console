package middleware_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/web/middleware"
)

type memoryStore struct {
	count    map[string]int64
	distinct map[string]map[string]bool
	marked   map[string]bool
}

func (m *memoryStore) Count(_ context.Context, key string, _ time.Duration) (int64, error) {
	m.count[key]++
	return m.count[key], nil
}

func (m *memoryStore) Distinct(_ context.Context, key, member string, _ time.Duration) (int64, error) {
	if m.distinct[key] == nil {
		m.distinct[key] = map[string]bool{}
	}
	m.distinct[key][member] = true
	return int64(len(m.distinct[key])), nil
}

func (m *memoryStore) Mark(_ context.Context, key string, _ time.Duration) error {
	m.marked[key] = true
	return nil
}

func (m *memoryStore) Marked(_ context.Context, key string) (bool, error) { return m.marked[key], nil }

// Opening flight after flight's route is collecting routes, however slowly it
// is done, and it marks every name the client goes by: its instance carries
// the mark to another address.
func TestReadingManyFlightsRoutesMarksTheClient(t *testing.T) {
	store := &memoryStore{count: map[string]int64{}, distinct: map[string]map[string]bool{}, marked: map[string]bool{}}
	th := middleware.NewThrottle(store, middleware.Limits{PerMinute: 1000, RoutesPerTenM: 3, SuspiciousFor: time.Hour},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	names := []string{"ip:192.0.2.7", "instance:abc"}
	for i := range 3 {
		assert.False(t, th.Suspicious(t.Context(), names, fmt.Sprintf("flight-%d", i)))
	}
	assert.False(t, th.Suspicious(t.Context(), names, "flight-0"), "the same flight again is not another one")
	assert.True(t, th.Suspicious(t.Context(), names, "flight-9"), "a fourth flight's route")
	assert.True(t, th.Suspicious(t.Context(), []string{"ip:203.0.113.1", "instance:abc"}, ""),
		"the instance is marked wherever it reads from")
}
