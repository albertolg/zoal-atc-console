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

// A Mode C readout is the pressure altitude, which a plugin that predates the
// field does not send. Absent stays unknown rather than reading as sea level,
// and a value that is not a number is not one.
func TestPressureAltitudeIsCarriedWhenItIsSent(t *testing.T) {
	report := func(pressure *float64) gateway.TelemetryReport {
		return gateway.TelemetryReport{ObservedAt: time.Now(), State: &wire.TelemetrySnapshot{
			LatitudeDeg: 42.58, LongitudeDeg: -81.70, AltitudeFtMSL: 37692,
			PressureAltitudeFt: pressure, COM1FreqMHz: 118.625,
		}}
	}
	at := 38000.0
	observed, err := observationFrom(report(&at))
	require.NoError(t, err)
	assert.True(t, observed.Ownship.PressureAltitudeKnown)
	assert.InDelta(t, 38000, observed.Ownship.PressureAltitudeFt, 1e-9)
	assert.InDelta(t, 38000, observed.Ownship.ReadoutFt(true), 1e-9)
	assert.InDelta(t, 37692, observed.Ownship.ReadoutFt(false), 1e-9)

	observed, err = observationFrom(report(nil))
	require.NoError(t, err)
	assert.False(t, observed.Ownship.PressureAltitudeKnown)
	assert.InDelta(t, 37692, observed.Ownship.ReadoutFt(true), 1e-9)

	broken := math.NaN()
	observed, err = observationFrom(report(&broken))
	require.NoError(t, err)
	assert.False(t, observed.Ownship.PressureAltitudeKnown)
}
