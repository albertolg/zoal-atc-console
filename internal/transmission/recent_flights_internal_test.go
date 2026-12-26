package transmission

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// slowList takes a second to read, or until the reader stops.
type slowList struct{ reads int }

func (s *slowList) List(ctx context.Context) ([]flight.Record, error) {
	s.reads++
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(time.Second):
		return []flight.Record{{ID: "real"}}, nil
	}
}

// A station that stops while it reads the list for the others leaves them to
// read it, and not with its own cancellation.
func TestAReaderWhoStopsDoesNotStopThoseWaitingForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var shared recentFlights
		flights := &slowList{}
		reading, stop := context.WithCancel(t.Context())
		go func() { _, _, _ = shared.list(reading, flights, time.Now) }()
		synctest.Wait()
		go func() { time.Sleep(time.Millisecond); stop() }()

		records, _, err := shared.list(t.Context(), flights, time.Now)
		require.NoError(t, err)
		assert.Len(t, records, 1)
		assert.Equal(t, 2, flights.reads)
	})
}
