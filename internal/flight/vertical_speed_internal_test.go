package flight

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// The rate an aircraft is climbing or descending at is carried as it sent it,
// because the ground ahead is measured with it. One no aircraft flies is none:
// a simulator placing an aircraft reports the jump as a rate.
func TestTheVerticalSpeedIsCarried(t *testing.T) {
	for sent, carried := range map[float64]float64{-740: -740, 2400: 2400, 0: 0, -90000: 0, math.Inf(1): 0} {
		observed, err := observationFrom(gateway.TelemetryReport{ObservedAt: time.Now(), State: &wire.TelemetrySnapshot{
			LatitudeDeg: 42.58, LongitudeDeg: -81.70, AltitudeFtMSL: 3000, COM1FreqMHz: 118.625, VerticalSpeedFPM: sent,
		}})
		require.NoError(t, err)
		assert.InDelta(t, carried, observed.Ownship.VerticalSpeedFpm, 1e-9)
	}
}
