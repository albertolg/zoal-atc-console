package flight_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
)

// The vertical speed comes back from the store with the rest of the report, and
// a later level report replaces it.
func TestTheVerticalSpeedIsKeptWithTheReport(t *testing.T) {
	projected := store(t)
	flights := flight.New(projected, &lease{held: true}, flight.FlightsConfig{})
	start := time.Now()
	for second, fpm := range []float64{-740, 0} {
		report := headingWest(start.Add(time.Duration(second)*time.Second), 43.6, -79.6)
		report.Ownship.VerticalSpeedFpm = fpm
		require.NoError(t, projected.Observe(t.Context(), report))
		record, found, err := flights.Get(t.Context(), "ACA252")
		require.NoError(t, err)
		require.True(t, found)
		assert.InDelta(t, fpm, record.Ownship.VerticalSpeedFpm, 1e-9)
	}
}
