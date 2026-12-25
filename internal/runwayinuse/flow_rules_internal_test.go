package runwayinuse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// reportedAt is a westerly wind with a clear sky at an hour of the day.
func reportedAt(hour, minute int) contract.Observation {
	return contract.Observation{
		Station: "CYOW", ObservedAt: time.Date(2026, 12, 24, hour, minute, 0, 0, time.UTC),
		Wind: contract.Wind{DirectionDeg: 250, SpeedKts: 8}, VisibilityMeters: 10000,
	}
}

func flowOn(name, runway string, change func(*navdata.Flow)) navdata.Flow {
	flow := navdata.Flow{Name: name, Runways: []navdata.FlowRule{{Runway: runway}}}
	if change != nil {
		change(&flow)
	}
	return flow
}

func chosenFlow(t *testing.T, observation contract.Observation, flows ...navdata.Flow) string {
	t.Helper()
	choice, found := Select(observation, true, flows, flowRunways, nil)
	require.True(t, found)
	return choice.Flow
}

func TestAFlowWithNoWindRuleIsUsedInAnyWind(t *testing.T) {
	assert.Equal(t, "Any", chosenFlow(t, reportedAt(12, 0), flowOn("Any", "07", nil)))
}

// A flow for the night is not used by day, and one that runs through midnight
// is used on both sides of it.
func TestAFlowIsUsedOnlyInItsHours(t *testing.T) {
	night := flowOn("Night", "07", func(f *navdata.Flow) { f.Hours = []navdata.FlowHours{{FromMin: 22 * 60, ToMin: 6 * 60}} })
	day := flowOn("Day", "25", nil)
	for _, tc := range []struct {
		hour, minute int
		flow         string
	}{{12, 0, "Day"}, {21, 59, "Day"}, {22, 0, "Night"}, {0, 0, "Night"}, {6, 0, "Night"}, {6, 1, "Day"}} {
		assert.Equal(t, tc.flow, chosenFlow(t, reportedAt(tc.hour, tc.minute), night, day), "%02d%02d", tc.hour, tc.minute)
	}

	split := flowOn("Split", "07", func(f *navdata.Flow) {
		f.Hours = []navdata.FlowHours{{FromMin: 12 * 60, ToMin: 24 * 60}, {FromMin: 0, ToMin: 3 * 60}}
	})
	assert.Equal(t, "Split", chosenFlow(t, reportedAt(23, 59), split, day))
	assert.Equal(t, "Split", chosenFlow(t, reportedAt(2, 0), split, day))
	assert.Equal(t, "Day", chosenFlow(t, reportedAt(4, 0), split, day))
}

func TestAFlowIsNotUsedUnderItsCeiling(t *testing.T) {
	visual := flowOn("Visual", "07", func(f *navdata.Flow) { f.CeilingFt = 1000 })
	for name, tc := range map[string]struct {
		change func(*contract.Observation)
		flow   string
	}{
		"clear":              {func(*contract.Observation) {}, "Visual"},
		"at the minimum":     {func(o *contract.Observation) { o.Clouds = []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 1000}} }, "Visual"},
		"scattered below it": {func(o *contract.Observation) { o.Clouds = []contract.CloudLayer{{Cover: "SCT", BaseFtAGL: 400}} }, "Visual"},
		"overcast below it":  {func(o *contract.Observation) { o.Clouds = []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 900}} }, "Instrument"},
		"on the ground":      {func(o *contract.Observation) { o.Clouds = []contract.CloudLayer{{Cover: "OVC"}} }, "Instrument"},
		"obscured":           {func(o *contract.Observation) { o.VerticalVisibilityFt = 200 }, "Instrument"},
	} {
		t.Run(name, func(t *testing.T) {
			observation := reportedAt(12, 0)
			tc.change(&observation)
			assert.Equal(t, tc.flow, chosenFlow(t, observation, visual, flowOn("Instrument", "25", nil)))
		})
	}
}

// The minimum is in statute miles, whatever unit the station reports in.
func TestAFlowIsNotUsedBelowItsVisibility(t *testing.T) {
	visual := flowOn("Visual", "07", func(f *navdata.Flow) { f.VisibilitySM = 3 })
	for meters, flow := range map[int]string{4828: "Visual", 4000: "Instrument", 800: "Instrument", 10000: "Visual", 0: "Visual"} {
		observation := reportedAt(12, 0)
		observation.VisibilityMeters = meters
		assert.Equal(t, flow, chosenFlow(t, observation, visual, flowOn("Instrument", "25", nil)), "%d metres", meters)
	}
	// Five fields write metres here. Ten kilometres or more still meets it.
	visual.VisibilitySM = 1750
	assert.Equal(t, "Visual", chosenFlow(t, reportedAt(12, 0), visual))
}

// The end of a flow's hours turns the field on the first report after it. A
// ceiling moves up and down like a wind, and waits for a second.
func TestAFieldTurnsAtOnceWhenItsFlowsHoursAreOver(t *testing.T) {
	flows := []navdata.Flow{
		flowOn("Night", "07", func(f *navdata.Flow) { f.Hours = []navdata.FlowHours{{FromMin: 22 * 60, ToMin: 6 * 60}} }),
		flowOn("Visual", "25", func(f *navdata.Flow) { f.CeilingFt = 1000 }),
		flowOn("Instrument", "07", nil),
	}
	weigh := func(current Decision, held bool, observation contract.Observation) (Decision, *Changeover) {
		observation.Wind.SpeedKts = 3
		fresh, chosen := Select(observation, true, flows, flowRunways, nil)
		next, _, change := Settle(current, held, fresh, chosen, observation, true, flows, flowRunways)
		return next, change
	}
	decision, _ := weigh(Decision{}, false, reportedAt(5, 0))
	require.Equal(t, "Night", decision.Flow)
	decision, change := weigh(decision, true, reportedAt(7, 0))
	require.NotNil(t, change)
	assert.Equal(t, "Visual", decision.Flow)
	assert.Contains(t, change.To.Reason, "the hours of Night are over")

	low := reportedAt(8, 0)
	low.Clouds = []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 500}}
	decision, change = weigh(decision, true, low)
	assert.Nil(t, change)
	low.ObservedAt = low.ObservedAt.Add(time.Hour)
	decision, change = weigh(decision, true, low)
	assert.NotNil(t, change)
	assert.Equal(t, "Instrument", decision.Flow)
}
