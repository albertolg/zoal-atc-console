package contract_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Choosing a runway is choosing the largest headwind, so the components are
// what a controller compares rather than the wind as reported. A wind a
// direction cannot be chosen from reports zero on every runway rather than a
// number that would send a aircraft downwind.
func TestTheWindIsResolvedIntoWhatEachRunwayWouldFeel(t *testing.T) {
	for _, test := range []struct {
		name string
		wind contract.Wind
		// headwind and crosswind on 270 and on 090: the two ends of a field
		// with parallel runways, where the choice is real.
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
		// A report that says VRB has a direction swinging past any single
		// number, so neither component can be believed.
		name:  "variable wind has no direction to resolve",
		wind:  contract.Wind{DirectionDeg: 270, Variable: true, SpeedKts: 20},
		known: false,
	}, {
		// Calm is no wind at all and every runway is into it, which is not the
		// same as wind from the north at nothing.
		name:  "calm wind is not a direction",
		wind:  contract.Wind{DirectionDeg: 0, Calm: true, SpeedKts: 0},
		known: false,
	}, {
		// A direction of zero with no speed is calm said badly, and must not be
		// resolved into a headwind on one runway and a tailwind on the other.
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

// A crosswind is positive whichever way it blows: what a controller needs is
// whether it is over the limit, and a negative one would compare smaller than
// no crosswind at all. The headwind on the same three is not always positive,
// and must not be.
func TestACrosswindIsAlwaysPositive(t *testing.T) {
	// Runway 270, wind at fifteen knots from each of three directions a
	// quarter of the way around it: the same amount across in every case,
	// because the angle off the centreline is the same, and the last of the
	// three is blowing from behind.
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

// A gust is not a component. The report carries it, and a controller may say
// it, but the runway choice is made on the sustained wind.
func TestAGustDoesNotChangeWhatARunwayFeels(t *testing.T) {
	steady := &contract.Wind{DirectionDeg: 270, SpeedKts: 12}
	gusting := &contract.Wind{DirectionDeg: 270, SpeedKts: 12, GustKts: 25}

	assert.InDelta(t, steady.HeadwindOn(270), gusting.HeadwindOn(270), 0.001)
	assert.InDelta(t, steady.CrosswindOn(270), gusting.CrosswindOn(270), 0.001)
}

// A broken or overcast layer is a ceiling; a few or scattered one is not,
// because an aircraft can see the ground through it and a controller may clear
// an aircraft below it.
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

// The ceiling is the lowest broken or overcast layer, whatever order the
// report listed them in, and a sky obscured gives a vertical visibility in its
// place because there is no layer to read a base from.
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
			// The sky obscured is reported instead of clouds, and the vertical
			// visibility is what stands in for the base.
			name: "a sky obscured has a vertical visibility",
			obs:  contract.Observation{VerticalVisibilityFt: 300},
			want: 300,
		}, {
			// Where both are reported the layer is the ceiling: it is a height
			// an aircraft can climb to, and the vertical visibility is the
			// observer's estimate of how far up the obscuration reaches.
			name: "a ceiling is read in preference to a vertical visibility",
			obs: contract.Observation{
				Clouds:               []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 800}},
				VerticalVisibilityFt: 300,
			},
			want: 800,
		}, {
			// A layer based at the field is the same as no layer: a base of
			// zero feet is indistinguishable from none published, so the
			// vertical visibility is what the console has.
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

// An airport nothing has reported for is absent rather than calm and clear: a
// controller with no observation must say so rather than read out a fair-weather
// report it made up.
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
