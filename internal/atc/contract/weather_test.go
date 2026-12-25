package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Runways are compared by their wind components. A wind with no usable
// direction gives zero on every runway.
func TestTheWindIsResolvedIntoWhatEachRunwayWouldFeel(t *testing.T) {
	for _, test := range []struct {
		name string
		wind contract.Wind
		// Components on 270 and 090, the two ends of one runway.
		head270, cross270 float64
		head090, cross090 float64
		known             bool
	}{{
		// Wind from 270 at twenty: straight down 270, straight up 090, and
		// nothing across either.
		name:    "a wind straight down one end",
		wind:    contract.Wind{DirectionDeg: 270, SpeedKts: 20},
		head270: 20, cross270: 0,
		head090: -20, cross090: 0,
		known: true,
	}, {
		// The same wind a quarter off: most of it down the runway, some across.
		name:    "a wind a quarter off the centreline",
		wind:    contract.Wind{DirectionDeg: 300, SpeedKts: 20},
		head270: 17.32, cross270: 10,
		head090: -17.32, cross090: 10,
		known: true,
	}, {
		// A VRB direction gives no component.
		name:  "variable wind has no direction to resolve",
		wind:  contract.Wind{DirectionDeg: 270, Variable: true, SpeedKts: 20},
		known: false,
	}, {
		// Calm is no wind at all, not a wind from the north.
		name:  "calm wind is not a direction",
		wind:  contract.Wind{DirectionDeg: 0, Calm: true, SpeedKts: 0},
		known: false,
	}, {
		// A direction of zero with no speed is not a wind.
		name:  "a direction with no speed is not a wind",
		wind:  contract.Wind{DirectionDeg: 0, SpeedKts: 0},
		known: false,
	}} {
		t.Run(test.name, func(t *testing.T) {
			wind := test.wind
			assert.Equal(t, test.known, wind.Known())
			assert.InDelta(t, test.head270, wind.HeadwindOn(270), 0.01)
			assert.InDelta(t, test.cross270, wind.CrosswindOn(270), 0.01)
			assert.InDelta(t, test.head090, wind.HeadwindOn(90), 0.01)
			assert.InDelta(t, test.cross090, wind.CrosswindOn(90), 0.01)
		})
	}
}

// A crosswind is a magnitude, so it can be compared with a limit. The headwind
// is signed.
func TestACrosswindIsAlwaysPositive(t *testing.T) {
	// Runway 270 with fifteen knots from three directions at the same angle off
	// the centreline: the crosswind is the same, and the last is a tailwind.
	for _, test := range []struct {
		name      string
		direction int
		headwind  float64
		crosswind float64
	}{
		{"off the left shoulder", 210, 7.5, 12.99},
		{"off the right shoulder", 330, 7.5, 12.99},
		{"from behind", 30, -7.5, 12.99},
	} {
		t.Run(test.name, func(t *testing.T) {
			wind := &contract.Wind{DirectionDeg: test.direction, SpeedKts: 15}
			assert.InDelta(t, test.crosswind, wind.CrosswindOn(270), 0.01)
			assert.GreaterOrEqual(t, wind.CrosswindOn(270), float64(0))
			assert.InDelta(t, test.headwind, wind.HeadwindOn(270), 0.01)
		})
	}
}

// Components use the sustained wind; the gust is only reported.
func TestAGustDoesNotChangeWhatARunwayFeels(t *testing.T) {
	steady := &contract.Wind{DirectionDeg: 270, SpeedKts: 12}
	gusting := &contract.Wind{DirectionDeg: 270, SpeedKts: 12, GustKts: 25}

	assert.InDelta(t, steady.HeadwindOn(270), gusting.HeadwindOn(270), 0.001)
	assert.InDelta(t, steady.CrosswindOn(270), gusting.CrosswindOn(270), 0.001)
}

// Only a broken or overcast layer is a ceiling.
func TestOnlyABrokenOrOvercastLayerIsACeiling(t *testing.T) {
	for _, test := range []struct {
		cover string
		want  bool
	}{
		{"BKN", true},
		{"OVC", true},
		{"FEW", false},
		{"SCT", false},
		{"SKC", false},
		{"", false},
	} {
		layer := &contract.CloudLayer{Cover: test.cover}
		assert.Equal(t, test.want, layer.Ceiling(), "%s is not a ceiling", test.cover)
	}
}

// The ceiling is the lowest broken or overcast layer, in whatever order they
// were reported. An obscured sky gives a vertical visibility instead.
func TestTheCeilingIsTheLowestLayerThatClosesTheSky(t *testing.T) {
	for _, test := range []struct {
		name string
		obs  contract.Observation
		want int
	}{
		{
			// An unsorted report: the ceiling is not the first layer.
			name: "the layers are not listed low to high",
			obs: contract.Observation{Clouds: []contract.CloudLayer{
				{Cover: "OVC", BaseFtAGL: 4500},
				{Cover: "BKN", BaseFtAGL: 1200},
				{Cover: "OVC", BaseFtAGL: 9000},
			}},
			want: 1200,
		}, {
			name: "a few or scattered layer closes nothing",
			obs: contract.Observation{Clouds: []contract.CloudLayer{
				{Cover: "FEW", BaseFtAGL: 2500},
				{Cover: "SCT", BaseFtAGL: 4000},
			}},
			want: 0,
		}, {
			name: "no clouds at all",
			obs:  contract.Observation{},
			want: 0,
		}, {
			// An obscured sky is reported instead of clouds.
			name: "a sky obscured has a vertical visibility",
			obs:  contract.Observation{VerticalVisibilityFt: 300},
			want: 300,
		}, {
			// Where both are reported the layer is used.
			name: "a ceiling is read in preference to a vertical visibility",
			obs: contract.Observation{
				Clouds:               []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 800}},
				VerticalVisibilityFt: 300,
			},
			want: 800,
		}, {
			// A base of zero cannot be told from none published, so the
			// vertical visibility is used.
			name: "a layer based at the field gives way to a vertical visibility",
			obs: contract.Observation{
				Clouds:               []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 0}},
				VerticalVisibilityFt: 200,
			},
			want: 200,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			obs := test.obs
			assert.Equal(t, test.want, obs.CeilingFtAGL())
		})
	}
}

// An airport nothing has reported for is absent rather than calm and clear.
func TestAnAirportNothingHasReportedForIsAbsent(t *testing.T) {
	observed := contract.Observation{Station: "CYYZ", Raw: "CYYZ 211753Z 27012G18KT 10SM BKN012 2/1 A2992"}
	weather := contract.WeatherFunc(func(ctx context.Context, airportID string) (contract.Observation, bool, error) {
		if airportID == "CYYZ" {
			return observed, true, nil
		}
		return contract.Observation{}, false, nil
	})

	report, found, err := weather.Observed(context.Background(), "CYYZ")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYYZ", report.Station)

	report, found, err = weather.Observed(context.Background(), "CYUL")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Equal(t, contract.Observation{}, report, "an absent report is empty, not calm and clear")
}
