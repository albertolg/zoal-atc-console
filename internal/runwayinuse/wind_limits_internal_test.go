package runwayinuse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func gusting(from, speed, gust int, phenomena ...string) contract.Observation {
	return contract.Observation{ObservedAt: windAt(0, from, speed).ObservedAt, VisibilityMeters: 16093, Phenomena: phenomena,
		Wind: contract.Wind{DirectionDeg: from, SpeedKts: speed, GustKts: gust}}
}

// denverFlow is the flow one report alone chooses for the field using a flow.
func denverFlow(airport *navdata.Airport, inUse string, observation contract.Observation) string {
	choice, _ := Select(observation, true, withWindLimits(airport, preferences["KDEN"].Winds, observation, inUse), airport.Surface.Runways, nil)
	return choice.Flow
}

// Denver keeps to its north and south runways up to the published crosswind, gusts
// included, and goes by its own directions past it.
func TestDenverStaysOnItsParallelsInALightCrosswind(t *testing.T) {
	for name, c := range map[string]struct {
		inUse       string
		observation contract.Observation
		want        string
	}{
		"the west hour of kden/4":                    {"North", gusting(290, 14, 0), "North"},
		"and with it gusting over the limit":         {"North", gusting(290, 14, 26), "West"},
		"steady over the limit":                      {"North", gusting(280, 22, 0), "West"},
		"in rain, inside the wet limit":              {"North", gusting(290, 14, 0, "-RA"), "North"},
		"in rain, past the wet limit":                {"North", gusting(290, 17, 0, "-SHRA"), "West"},
		"rain only in the vicinity":                  {"North", gusting(290, 17, 0, "VCSH"), "North"},
		"in snow":                                    {"North", gusting(290, 14, 0, "-SN"), "West"},
		"freezing rain":                              {"North", gusting(290, 14, 0, "-FZRA"), "West"},
		"a thunderstorm nearby":                      {"North", gusting(290, 14, 0, "VCTS"), "West"},
		"any wind behind it":                         {"North", gusting(265, 14, 0), "West"},
		"south, with the wind from the west":         {"South", gusting(240, 14, 0), "South"},
		"north, with the wind from the east":         {"North", gusting(60, 12, 0), "North"},
		"straight along, as strong as it likes":      {"North", gusting(350, 45, 60), "North"},
		"its own directions, past the limit":         {"North", gusting(310, 35, 0), "North"},
		"calm":                                       {"West", contract.Observation{ObservedAt: windAt(0, 0, 0).ObservedAt, Wind: contract.Wind{Calm: true}}, "North"},
		"turned to only well inside, the crosswind":  {"West", gusting(280, 18, 0), "West"},
		"turned to well inside, the crosswind":       {"West", gusting(290, 14, 0), "North"},
		"turned to only well inside, the wind ahead": {"West", gusting(275, 14, 0), "West"},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.want, denverFlow(denver(), c.inUse, c.observation))
		})
	}
	fog := gusting(290, 14, 0)
	fog.VisibilityMeters = 800
	assert.Equal(t, "West", denverFlow(denver(), "North", fog))
}

// A field without wind limits is decided by its own flows, untouched.
func TestAFieldWithoutWindLimitsKeepsItsFlows(t *testing.T) {
	airport := denver()
	for _, icao := range []string{"KATL", "KDFW", "KSAN", "CYOW"} {
		assert.Empty(t, preferences[icao].Winds, icao)
		assert.Equal(t, airport.Flows, withWindLimits(airport, preferences[icao].Winds, gusting(290, 14, 0), "North"), icao)
	}
	before := denver()
	withWindLimits(airport, preferences["KDEN"].Winds, gusting(290, 14, 0), "North")
	assert.Equal(t, before.Flows, airport.Flows, "the dataset's own flows are not changed")
}

// turns flies the field through winds five minutes apart and says what it turned to.
func turns(t *testing.T, winds ...contract.Wind) []string {
	t.Helper()
	airport, decision, held := denver(), Decision{}, false
	var out []string
	for i, wind := range winds {
		observation := contract.Observation{ObservedAt: windAt(0, 0, 0).ObservedAt.Add(time.Duration(i) * 5 * time.Minute), Wind: wind}
		fresh, chosen := Select(observation, true, withWindLimits(airport, preferences["KDEN"].Winds, observation, decision.Flow), airport.Surface.Runways, nil)
		next, _, change := Settle(decision, held, fresh, chosen, observation, true, airport.Flows, airport.Surface.Runways)
		if change != nil {
			out = append(out, change.To.Flow)
		}
		decision, held = next, true
	}
	require.NotEmpty(t, decision.Flow)
	return out
}

// A wind that stays about a limit turns the field once at most, even when each value
// lasts long enough to be confirmed.
func TestAWindOnTheLimitDoesNotTurnTheFieldBackAndForth(t *testing.T) {
	swinging := func(one, other contract.Wind) []contract.Wind {
		winds := []contract.Wind{{DirectionDeg: 340, SpeedKts: 10}}
		for range 6 {
			winds = append(winds, one, one, one, other, other, other)
		}
		return winds
	}
	assert.Equal(t, []string{"West"}, turns(t, swinging(contract.Wind{DirectionDeg: 280, SpeedKts: 21}, contract.Wind{DirectionDeg: 280, SpeedKts: 19})...), "the crosswind")
	assert.Equal(t, []string{"West"}, turns(t, swinging(contract.Wind{DirectionDeg: 290, SpeedKts: 15, GustKts: 23}, contract.Wind{DirectionDeg: 290, SpeedKts: 15, GustKts: 20})...), "the gusts")
	assert.Equal(t, []string{"West"}, turns(t, swinging(contract.Wind{DirectionDeg: 265, SpeedKts: 12}, contract.Wind{DirectionDeg: 277, SpeedKts: 12})...), "from ahead to behind")
	assert.Empty(t, turns(t, swinging(contract.Wind{DirectionDeg: 295, SpeedKts: 14}, contract.Wind{DirectionDeg: 305, SpeedKts: 14})...), "the simulator's own boundary")
}

func TestAWindLimitNeedsItsFlowsAndBothFigures(t *testing.T) {
	for _, winds := range []string{"{crosswind_kts: 20, wet_crosswind_kts: 15}", "{flows: [North], crosswind_kts: 20}", "{flows: [North], wet_crosswind_kts: 15}"} {
		_, err := ParsePreferences([]byte("airports:\n  KDEN:\n    calm_wind: \"35L\"\n    source: x\n    winds: " + winds + "\n"))
		assert.Error(t, err, winds)
	}
}
