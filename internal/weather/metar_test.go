package weather_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/weather"
)

var issued = time.Date(2026, 8, 27, 18, 0, 0, 0, time.UTC)

// Reports taken verbatim from the shipped real-weather file.
func TestReportsFromTheSimulator(t *testing.T) {
	tests := map[string]func(*testing.T, contract.Observation){
		"CYOW 271800Z 20014KT 15SM SCT015 BKN030 23/20 A2981 RMK SC4SC1 SLP098": func(t *testing.T, o contract.Observation) {
			assert.Equal(t, "CYOW", o.Station)
			assert.Equal(t, 200, o.Wind.DirectionDeg)
			assert.Equal(t, 14, o.Wind.SpeedKts)
			assert.Zero(t, o.Wind.GustKts)
			assert.Equal(t, 24140, o.VisibilityMeters)
			assert.Equal(t, 3000, o.CeilingFtAGL(), "BKN030 is the ceiling, SCT015 is not")
			assert.InDelta(t, 29.81, o.AltimeterInHg, 0.001)
			assert.InDelta(t, 1009.5, o.AltimeterHPa, 0.5)
			assert.Equal(t, contract.PressureInHg, o.AltimeterUnit,
				"Ottawa reported inches, which is what a controller there says")
			require.NotNil(t, o.TemperatureC)
			assert.Equal(t, 23, *o.TemperatureC)
			assert.Equal(t, 20, *o.DewpointC)
		},
		"CYYZ 271800Z 26013G20KT 15SM SCT035 BKN060 25/16 A2987": func(t *testing.T, o contract.Observation) {
			assert.Equal(t, 13, o.Wind.SpeedKts)
			assert.Equal(t, 20, o.Wind.GustKts)
			assert.Equal(t, 6000, o.CeilingFtAGL())
		},
		"ANYN 271700Z VRB02KT 9999 FEW020 28/25 Q1010": func(t *testing.T, o contract.Observation) {
			assert.True(t, o.Wind.Variable, "a variable wind is not a wind from the north")
			assert.False(t, o.Wind.Known())
			assert.Equal(t, 10000, o.VisibilityMeters, "9999 means ten kilometres or more")
			assert.Zero(t, o.CeilingFtAGL(), "few is not a ceiling")
			assert.InDelta(t, 1010, o.AltimeterHPa, 0.01)
			assert.Equal(t, contract.PressureHPa, o.AltimeterUnit,
				"a station reporting Q gives a QNH, converted inches are not what it said")
		},
		"BGSF 271750Z AUTO 23007KT 9999NDV SCT160/// 11/02 Q1017": func(t *testing.T, o contract.Observation) {
			assert.True(t, o.Auto)
			assert.Equal(t, 10000, o.VisibilityMeters, "NDV still carries a distance")
		},
		"EGLL 271750Z 00000KT CAVOK M03/M07 Q1032": func(t *testing.T, o contract.Observation) {
			assert.True(t, o.Wind.Calm, "calm is every runway into wind, not zero degrees")
			assert.True(t, o.CAVOK)
			assert.Equal(t, -3, *o.TemperatureC)
			assert.Equal(t, -7, *o.DewpointC)
		},
		"KJFK 271751Z 18004KT 1/2SM -RA BR VV008 12/11 A2995": func(t *testing.T, o contract.Observation) {
			assert.Equal(t, 805, o.VisibilityMeters, "half a statute mile")
			assert.Equal(t, 800, o.CeilingFtAGL(), "vertical visibility stands in for a ceiling")
			assert.Equal(t, []string{"-RA", "BR"}, o.Phenomena)
		},
		"CBAR 271800Z AUTO 25009KT ////SM ////// 05/02 A3007 RMK VIS MISG": func(t *testing.T, o contract.Observation) {
			assert.Zero(t, o.VisibilityMeters, "a station saying it cannot see is not a station reporting zero")
			assert.InDelta(t, 30.07, o.AltimeterInHg, 0.001)
		},
	}
	for line, check := range tests {
		t.Run(line[:4], func(t *testing.T) {
			observation, ok := weather.ParseReport(line, issued, issued)
			require.True(t, ok)
			check(t, observation)
		})
	}
}

func TestObservationTimeComesFromTheReport(t *testing.T) {
	observation, ok := weather.ParseReport("CYOW 271800Z 20014KT", issued, issued)
	require.True(t, ok)
	assert.Equal(t, time.Date(2026, 8, 27, 18, 0, 0, 0, time.UTC), observation.ObservedAt)

	// A report timestamped the 31st, delivered on the 1st, is last month's.
	delivered := time.Date(2026, 9, 1, 0, 30, 0, 0, time.UTC)
	observation, ok = weather.ParseReport("CYOW 312350Z 20014KT", delivered, delivered)
	require.True(t, ok)
	assert.Equal(t, 8, int(observation.ObservedAt.Month()))
}

func TestBundleIsEveryStationTheSimulatorKnows(t *testing.T) {
	observations := weather.ParseBundle(`2026/08/27 17:00
ANYN 271700Z VRB02KT 9999 FEW020 28/25 Q1010

2026/08/27 18:00
CYOW 271800Z 20014KT 15SM SCT015 BKN030 23/20 A2981

not a report at all
`, issued)
	require.Len(t, observations, 2)
	assert.Equal(t, "ANYN", observations[0].Station)
	assert.Equal(t, "CYOW", observations[1].Station)
}

func TestWindComponentsChooseARunway(t *testing.T) {
	// 200 at 14, against runway 25 (heading 250) and runway 07 (heading 070).
	wind := contract.Wind{DirectionDeg: 200, SpeedKts: 14}
	assert.Greater(t, wind.HeadwindOn(250), 0.0, "25 is into this wind")
	assert.Less(t, wind.HeadwindOn(70), 0.0, "07 is downwind")
	assert.InDelta(t, wind.CrosswindOn(250), wind.CrosswindOn(70), 0.001,
		"the crosswind is the same size on either end")
}
