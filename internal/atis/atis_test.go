package atis_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atis"
)

var noon = time.Date(2026, 9, 16, 15, 0, 0, 0, time.UTC)

// letters is the letter store, in memory and with the same behaviour as the
// Redis one: the same conditions keep the letter, different ones advance it.
type letters struct{ letter, fingerprint string }

func (l *letters) Letter(_ context.Context, _, fingerprint string) (string, error) {
	if l.letter != "" && l.fingerprint == fingerprint {
		return l.letter, nil
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	next := "A"
	if l.letter != "" {
		for i, char := range alphabet {
			if string(char) == l.letter {
				next = string(alphabet[(i+1)%26])
				break
			}
		}
	}
	l.letter, l.fingerprint = next, fingerprint
	return next, nil
}

// ottawa is a real CYOW report.
func ottawa() contract.Observation {
	return contract.Observation{
		Station: "CYOW", ObservedAt: noon,
		Wind:             contract.Wind{DirectionDeg: 270, SpeedKts: 8},
		VisibilityMeters: 24140,
		Clouds:           []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 2900}},
		TemperatureC:     new(22), DewpointC: new(17), AltimeterInHg: 30.27,
	}
}

func serving(t *testing.T, observation contract.Observation, published bool, held *letters) *atis.Service {
	t.Helper()
	service, err := atis.New(
		atis.ChannelsFunc(func(context.Context, string) (contract.FrequencyHz, bool, error) {
			return 121150000, published, nil
		}),
		contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			return observation, observation.Station != "", nil
		}),
		held, atis.ServiceConfig{
			Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
				return contract.RunwayInUse{Runway: "25"}, true, nil
			}),
			Now: func() time.Time { return noon.Add(5 * time.Minute) },
		})
	require.NoError(t, err)
	return service
}

func TestTheBroadcastCarriesTheFieldsOwnConditionsAndALetter(t *testing.T) {
	service := serving(t, ottawa(), true, &letters{})

	broadcast, found, err := service.Current(context.Background(), "cyow")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYOW", broadcast.Facility)
	assert.Equal(t, contract.FrequencyHz(121150000), broadcast.FrequencyHz)
	assert.Equal(t, "25", broadcast.Runways.Runway)
	assert.Equal(t, noon, broadcast.ObservedAt)
	assert.Equal(t, "A", broadcast.Letter)
	assert.True(t, broadcast.Current())
}

// A new report with the same conditions in it is not a change, so it keeps the
// letter.
func TestANewReportOfTheSameConditionsKeepsTheLetter(t *testing.T) {
	held := &letters{}
	first, _, err := serving(t, ottawa(), true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)

	later := ottawa()
	later.ObservedAt = noon.Add(30 * time.Minute)
	later.TemperatureC = new(23)
	later.Raw = "a different string entirely"
	again, _, err := serving(t, later, true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)

	assert.Equal(t, first.Letter, again.Letter, "a new observation time is not a new ATIS")
}

// Jitter inside a category is not a change either, such as a ceiling or a wind
// direction that moves without crossing a boundary.
func TestJitterInsideACategoryKeepsTheLetter(t *testing.T) {
	held := &letters{}
	first, _, err := serving(t, ottawa(), true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)

	jittered := ottawa()
	jittered.Wind.DirectionDeg = 272
	jittered.Clouds = []contract.CloudLayer{{Cover: "BKN", BaseFtAGL: 2800}}
	jittered.VisibilityMeters = 20000
	again, _, err := serving(t, jittered, true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	assert.Equal(t, first.Letter, again.Letter)
}

func TestAMaterialChangeAdvancesTheLetter(t *testing.T) {
	for name, changed := range map[string]func(contract.Observation) contract.Observation{
		"the wind backs": func(o contract.Observation) contract.Observation {
			o.Wind.DirectionDeg = 180
			return o
		},
		"it starts gusting": func(o contract.Observation) contract.Observation {
			o.Wind.GustKts = 25
			return o
		},
		"the ceiling drops through a category": func(o contract.Observation) contract.Observation {
			o.Clouds = []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 600}}
			return o
		},
		"the visibility drops through a category": func(o contract.Observation) contract.Observation {
			o.VisibilityMeters = 1200
			return o
		},
		"the altimeter moves": func(o contract.Observation) contract.Observation {
			o.AltimeterInHg = 29.92
			return o
		},
	} {
		t.Run(name, func(t *testing.T) {
			held := &letters{}
			first, _, err := serving(t, ottawa(), true, held).Current(context.Background(), "CYOW")
			require.NoError(t, err)
			again, _, err := serving(t, changed(ottawa()), true, held).Current(context.Background(), "CYOW")
			require.NoError(t, err)
			assert.NotEqual(t, first.Letter, again.Letter)
			assert.Equal(t, "B", again.Letter)
		})
	}
}

// A field that broadcasts no ATIS is absent, which is the one case a controller
// may say the field has none.
func TestAFieldThatPublishesNoATISIsAbsent(t *testing.T) {
	_, found, err := serving(t, ottawa(), false, &letters{}).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	assert.False(t, found)
}

// A field whose broadcast this console cannot read is a broadcast with no
// letter, and never no broadcast. The controller may not say the field has no
// ATIS, and may not verify a letter either.
func TestAnUnreadableBroadcastIsStillABroadcast(t *testing.T) {
	stale := ottawa()
	stale.ObservedAt = noon.Add(-4 * time.Hour)
	broadcast, found, err := serving(t, stale, true, &letters{}).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	require.True(t, found, "the field still broadcasts")
	assert.Empty(t, broadcast.Letter)
	assert.False(t, broadcast.Current())

	none, found, err := serving(t, contract.Observation{}, true, &letters{}).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	require.True(t, found)
	assert.Empty(t, none.Letter)
}

// What a pilot says is a letter however they say it, and what they did not say
// is never the current one.
func TestAPilotsStatedLetterIsCompared(t *testing.T) {
	broadcast := contract.Broadcast{Letter: "B"}
	for _, stated := range []string{"B", "b", "Bravo", "bravo", " BRAVO ", "information bravo"} {
		assert.True(t, broadcast.Has(stated), "%q", stated)
	}
	for _, stated := range []string{"", "C", "Charlie", "information", "two"} {
		assert.False(t, broadcast.Has(stated), "%q", stated)
	}
	assert.False(t, (&contract.Broadcast{}).Has("Bravo"), "a field with no letter has nothing to match")
}

// A second landing runway opening is a new broadcast, though the first is the same.
func TestAnotherLandingRunwayIsANewLetter(t *testing.T) {
	held, landing := &letters{}, []string{"35L"}
	service, err := atis.New(atis.ChannelsFunc(onAir), reporting(ottawa()), held, atis.ServiceConfig{
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "35L", Landing: landing, Departing: []string{"34L"}}, true, nil
		}),
		Now: func() time.Time { return noon.Add(5 * time.Minute) },
	})
	require.NoError(t, err)
	first, _, err := service.Current(t.Context(), "CYOW")
	require.NoError(t, err)
	landing = []string{"35L", "35R"}
	second, _, err := service.Current(t.Context(), "CYOW")
	require.NoError(t, err)
	assert.NotEqual(t, first.Letter, second.Letter)
	assert.Equal(t, landing, second.Runways.Landing)
}
