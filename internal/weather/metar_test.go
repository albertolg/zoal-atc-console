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

func reported(t *testing.T, line string) contract.Observation {
	t.Helper()
	observation, ok := weather.ParseReport(line, issued, issued)
	require.True(t, ok, line)
	return observation
}

func TestWindInMetresPerSecondIsReadInKnots(t *testing.T) {
	wind := reported(t, "ZBAA 271800Z 03005G11MPS 9999 Q1010").Wind
	assert.Equal(t, 30, wind.DirectionDeg)
	assert.Equal(t, 10, wind.SpeedKts)
	assert.Equal(t, 21, wind.GustKts)
}

func TestASwingingWindKeepsItsMeanAndItsBounds(t *testing.T) {
	wind := reported(t, "CYOW 271800Z 24012KT 210V270 15SM").Wind
	assert.Equal(t, 240, wind.DirectionDeg)
	assert.Equal(t, 210, wind.VariableFromDeg)
	assert.Equal(t, 270, wind.VariableToDeg)
	assert.False(t, wind.Variable, "it has a direction, unlike VRB")
}

// Calm is every runway into wind, so a broken sensor must never be read as it.
func TestAWindThatCannotBeReadIsNotCalm(t *testing.T) {
	for _, group := range []string{"/////KT", "///00KT", "24OO5KT", "240G15KT", "24012GXXKT", "ABC12KT", "012KT"} {
		assert.Equal(t, contract.Wind{}, reported(t, "CYOW 271800Z "+group+" 15SM").Wind, group)
	}
}

func TestVisibilityInFractionsOfAMile(t *testing.T) {
	for group, metres := range map[string]int{
		"1 1/2SM": 2414,
		"M1/4SM":  402,
		"2SM":     3219,
		"0800":    800,
		"1/0SM":   0,
		"X/2SM":   0,
	} {
		assert.Equal(t, metres, reported(t, "KJFK 271751Z 18004KT "+group+" A2995").VisibilityMeters, group)
	}
}

func TestAReportedLayerIsItsCoverItsBaseAndWhetherItIsConvective(t *testing.T) {
	observation := reported(t, "KJFK 271751Z 18004KT 10SM TSRA FEW008 BKN020CB OVC060 BKN/// XXX010 A2995")
	assert.Equal(t, []contract.CloudLayer{
		{Cover: "FEW", BaseFtAGL: 800},
		{Cover: "BKN", BaseFtAGL: 2000, Convective: true},
		{Cover: "OVC", BaseFtAGL: 6000},
	}, observation.Clouds, "a layer with no height is no layer")
	assert.Equal(t, 2000, observation.CeilingFtAGL())

	assert.Empty(t, reported(t, "KJFK 271751Z 18004KT 10SM CLR A2995").Clouds)
}

func TestATemperatureStandsWithoutItsDewpoint(t *testing.T) {
	observation := reported(t, "KJFK 271751Z 18004KT 20/ A2995")
	require.NotNil(t, observation.TemperatureC)
	assert.Equal(t, 20, *observation.TemperatureC)
	assert.Nil(t, observation.DewpointC, "zero would be a dewpoint nobody measured")

	observation = reported(t, "KJFK 271751Z 18004KT /////  //// A2995")
	assert.Nil(t, observation.TemperatureC)
}

// A pilot sets what is read out, so a pressure that is not one is left unsaid.
func TestAPressureThatCannotBeReadIsLeftUnsaid(t *testing.T) {
	for _, group := range []string{"A////", "Q10X3", "A299", "B2992"} {
		observation := reported(t, "KJFK 271751Z 18004KT "+group)
		assert.Zero(t, observation.AltimeterInHg, group)
		assert.Zero(t, observation.AltimeterHPa, group)
		assert.Empty(t, observation.AltimeterUnit, group)
	}
}

// Remarks repeat the shapes of the report with other meanings.
func TestNothingInTheRemarksIsRead(t *testing.T) {
	observation := reported(t, "KJFK 271751Z 18004KT 10SM A2995 RMK 36050KT 1/4SM FG OVC001 A2800")
	assert.Equal(t, 180, observation.Wind.DirectionDeg)
	assert.Equal(t, 16093, observation.VisibilityMeters)
	assert.InDelta(t, 29.95, observation.AltimeterInHg, 0.001)
	assert.Empty(t, observation.Phenomena)
	assert.Empty(t, observation.Clouds)
}

func TestOnlyPresentWeatherIsKeptAsWeather(t *testing.T) {
	observation := reported(t, "EGLL 271750Z 24012KT 3000 R27L/1200 +TSRAGR VCSH RAXX RAB Q1012 NOSIG")
	assert.Equal(t, []string{"+TSRAGR", "VCSH"}, observation.Phenomena)
}

func TestAReportWithItsKindInFrontIsTheSameReport(t *testing.T) {
	for _, kind := range []string{"METAR", "SPECI"} {
		observation := reported(t, kind+" CYOW 271800Z 20014KT")
		assert.Equal(t, "CYOW", observation.Station)
		assert.Equal(t, issued, observation.ObservedAt)
	}
}

func TestALineWithNoStationIsNoReport(t *testing.T) {
	for _, line := range []string{
		"", "CYOW", "METAR CYOW", "METAR", "OTT 271800Z 20014KT", "1234 271800Z 20014KT", "cyow 271800Z 20014KT",
	} {
		_, ok := weather.ParseReport(line, issued, issued)
		assert.False(t, ok, "%q", line)
	}
}

func TestATimeThatIsNoTimeIsTheDeliverys(t *testing.T) {
	for _, group := range []string{"321800Z", "001800Z", "272400Z", "271860Z", "271800", "20014KT", "27//00Z"} {
		assert.Equal(t, issued, reported(t, "CYOW "+group+" A2981").ObservedAt, group)
	}
}

func TestAReportsDayIsTheLastDayThatHadIt(t *testing.T) {
	for name, test := range map[string]struct {
		group           string
		delivered, want time.Time
	}{
		"across a month too short to have the day": {"302350Z",
			time.Date(2026, 3, 1, 0, 30, 0, 0, time.UTC), time.Date(2026, 1, 30, 23, 50, 0, 0, time.UTC)},
		"across the year": {"312350Z",
			time.Date(2027, 1, 1, 0, 30, 0, 0, time.UTC), time.Date(2026, 12, 31, 23, 50, 0, 0, time.UTC)},
		"a station whose clock is a little fast": {"280005Z",
			time.Date(2026, 8, 27, 23, 55, 0, 0, time.UTC), time.Date(2026, 8, 28, 0, 5, 0, 0, time.UTC)},
	} {
		t.Run(name, func(t *testing.T) {
			// With no issue time the moment it was read places it.
			observation, ok := weather.ParseReport("CYOW "+test.group+" 20014KT", time.Time{}, test.delivered)
			require.True(t, ok)
			assert.Equal(t, test.want, observation.ObservedAt)
		})
	}
}

// A trend is what the field expects, written in the groups that say what it
// has. Read as one report, a clear morning at Heathrow became a gale.
func TestAForecastIsNotTheWeatherNow(t *testing.T) {
	for _, trend := range []string{
		"TEMPO 28020G35KT 2000 SHRA BKN008", "BECMG 28020KT 3000 BR OVC004", "NOSIG 28020KT",
		"TEMPO FM1830 28020G35KT 2000 RMK 1/4SM",
	} {
		observation := reported(t, "EGLL 271750Z 24012KT 9999 SCT030 18/10 Q1012 "+trend)
		assert.Equal(t, contract.Wind{DirectionDeg: 240, SpeedKts: 12}, observation.Wind, trend)
		assert.Equal(t, 10000, observation.VisibilityMeters, trend)
		assert.Zero(t, observation.CeilingFtAGL(), trend)
		assert.Empty(t, observation.Phenomena, trend)
	}
}

// A station with nothing to report has not reported a calm clear day, which
// would replace the last weather it did report.
func TestAStationWithNoReportHasMadeNone(t *testing.T) {
	for _, line := range []string{"EGLL 271750Z NIL", "METAR EGLL NIL"} {
		_, ok := weather.ParseReport(line, issued, issued)
		assert.False(t, ok, line)
	}
}

func TestACorrectionIsReadWhereverItSaysSo(t *testing.T) {
	for _, line := range []string{"METAR COR CYOW 271800Z 20014KT", "METAR CYOW 271800Z COR 20014KT"} {
		observation := reported(t, line)
		assert.Equal(t, "CYOW", observation.Station, line)
		assert.Equal(t, 200, observation.Wind.DirectionDeg, line)
	}
}

func TestVisibilityBeyondWhatIsMeasuredIsStillVisibility(t *testing.T) {
	assert.Equal(t, 9656, reported(t, "KJFK 271751Z 18004KT P6SM").VisibilityMeters)
	assert.Equal(t, 402, reported(t, "KJFK 271751Z 18004KT M1/4SM").VisibilityMeters)
}
