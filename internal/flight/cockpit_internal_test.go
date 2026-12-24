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

// What the instruments are set to is carried where the aircraft sent it, and
// left unknown where it did not: a plugin that predates the readings is not an
// aircraft with zero selected. A value no instrument can show is not one.
func TestTheCockpitIsCarriedWhereItWasSent(t *testing.T) {
	report := func(selected, baro, heading *float64, mode int) gateway.TelemetryReport {
		return gateway.TelemetryReport{ObservedAt: time.Now(), State: &wire.TelemetrySnapshot{
			LatitudeDeg: 42.58, LongitudeDeg: -81.70, AltitudeFtMSL: 37692, COM1FreqMHz: 118.625,
			SelectedAltitudeFt: selected, BaroSettingInHg: baro, SelectedHeadingDeg: heading, TransponderMode: mode,
		}}
	}
	selected, baro, heading := 39000.0, 29.92, 101.0
	observed, err := observationFrom(report(&selected, &baro, &heading, 3))
	require.NoError(t, err)
	cockpit := observed.Ownship.Cockpit
	require.NotNil(t, cockpit)
	require.NotNil(t, cockpit.SelectedAltitudeFt)
	assert.InDelta(t, 39000, *cockpit.SelectedAltitudeFt, 1e-9)
	assert.InDelta(t, 29.92, *cockpit.BaroSettingInHg, 1e-9)
	assert.InDelta(t, 101, *cockpit.SelectedHeadingDeg, 1e-9)
	assert.Equal(t, 3, *cockpit.TransponderMode)

	observed, err = observationFrom(report(nil, nil, nil, 1))
	require.NoError(t, err)
	require.NotNil(t, observed.Ownship.Cockpit, "the transponder's mode is in every frame")
	assert.Nil(t, observed.Ownship.Cockpit.SelectedAltitudeFt, "a plugin that predates it sent none")
	assert.Equal(t, 1, *observed.Ownship.Cockpit.TransponderMode)

	// The air the aircraft is in comes with every shipped frame, and was dropped
	// until a pilot asked about the winds at their level.
	windy := report(nil, nil, nil, 3)
	windy.State.WindDirectionDeg, windy.State.WindSpeedKt, windy.State.TemperatureC = 275, 88, -56
	observed, err = observationFrom(windy)
	require.NoError(t, err)
	require.NotNil(t, observed.Ownship.Cockpit.WindSpeedKts)
	assert.InDelta(t, 275, *observed.Ownship.Cockpit.WindDirectionDeg, 1e-9)
	assert.InDelta(t, 88, *observed.Ownship.Cockpit.WindSpeedKts, 1e-9)
	assert.InDelta(t, -56, *observed.Ownship.Cockpit.TemperatureC, 1e-9)

	broken, absurd := math.NaN(), 2.5
	observed, err = observationFrom(report(&broken, &absurd, nil, 3))
	require.NoError(t, err)
	assert.Nil(t, observed.Ownship.Cockpit.SelectedAltitudeFt)
	assert.Nil(t, observed.Ownship.Cockpit.BaroSettingInHg, "2.5 inches is no altimeter setting")
}
