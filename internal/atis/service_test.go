package atis_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atis"
)

// unreachableLetters is a letter store this console cannot get to.
type unreachableLetters struct{ err error }

func (u *unreachableLetters) Letter(context.Context, string, string) (string, error) {
	return "", u.err
}

// onAir is a field that publishes an ATIS frequency.
func onAir(context.Context, string) (contract.FrequencyHz, bool, error) {
	return 121150000, true, nil
}

// reporting is a weather source with one report to give for every field.
func reporting(observation contract.Observation) contract.WeatherFunc {
	return func(context.Context, string) (contract.Observation, bool, error) {
		return observation, true, nil
	}
}

// lettersOver is the letter a field gives one set of conditions, then the
// letter it gives the next.
func lettersOver(t *testing.T, before, after contract.Observation) (string, string) {
	t.Helper()
	held := &letters{}
	first, _, err := serving(t, before, true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	require.NotEmpty(t, first.Letter)
	second, _, err := serving(t, after, true, held).Current(context.Background(), "CYOW")
	require.NoError(t, err)
	return first.Letter, second.Letter
}

// The numbers in minima are what a pilot may or may not fly in, so the letter
// has to move on the metre that crosses one.
func TestVisibilityCrossingAMinimumAdvancesTheLetter(t *testing.T) {
	seeing := func(meters int) contract.Observation {
		report := ottawa()
		report.VisibilityMeters = meters
		return report
	}
	for name, step := range map[string]struct {
		before, after int
		advances      bool
	}{
		"up to half a mile":          {799, 800, true},
		"up to three miles":          {4799, 4800, true},
		"up to five miles":           {7999, 8000, true},
		"half a mile to under three": {800, 4799, true},
		"below half a mile":          {100, 799, false},
		"between three and five":     {4800, 7999, false},
		"beyond five":                {8000, 10000, false},
		"no longer reported":         {400, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := lettersOver(t, seeing(step.before), seeing(step.after))
			assert.Equal(t, step.advances, first != second)
		})
	}
}

// A ceiling is the same idea, and having none at all is a sky of its own: a
// broken layer forming at any height is news to a pilot who was told of none.
func TestACeilingCrossingAMinimumAdvancesTheLetter(t *testing.T) {
	under := func(feet int) contract.Observation {
		report := ottawa()
		report.Clouds = nil
		if feet > 0 {
			report.Clouds = []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: feet}}
		}
		return report
	}
	for name, step := range map[string]struct {
		before, after int
		advances      bool
	}{
		"up to 200 feet":          {199, 200, true},
		"up to 500 feet":          {499, 500, true},
		"up to 1,000 feet":        {999, 1000, true},
		"well up from low to mid": {2500, 4500, true},
		"a high layer forms":      {0, 4500, true},
		"a low layer clears":      {100, 0, true},
		"below 200 feet":          {100, 199, false},
		"200 to 500 feet":         {200, 499, false},
		"500 to 1,000 feet":       {500, 999, false},
		"well above the field":    {4500, 9000, false},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := lettersOver(t, under(step.before), under(step.after))
			assert.Equal(t, step.advances, first != second)
		})
	}
}

// A console wired without one of these would fail on the first pilot to ask.
// It says so at startup instead, and says which one is missing.
func TestAServiceMissingASourceIsRefusedByName(t *testing.T) {
	weather := reporting(ottawa())
	for name, build := range map[string]func() (*atis.Service, error){
		"channels": func() (*atis.Service, error) {
			return atis.New(nil, weather, &letters{}, atis.ServiceConfig{})
		},
		"weather": func() (*atis.Service, error) {
			return atis.New(atis.ChannelsFunc(onAir), nil, &letters{}, atis.ServiceConfig{})
		},
		"letter": func() (*atis.Service, error) {
			return atis.New(atis.ChannelsFunc(onAir), weather, nil, atis.ServiceConfig{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			service, err := build()
			require.ErrorContains(t, err, name)
			assert.Nil(t, service)
		})
	}
}

// With nothing configured the service runs on the real clock and gives a report
// ninety minutes, so an hourly one is still on the air and one from two hours
// ago is not.
func TestAnUnconfiguredServiceKeepsAReportForNinetyMinutes(t *testing.T) {
	for name, report := range map[string]struct {
		age     time.Duration
		current bool
	}{
		"an hour and a quarter old": {75 * time.Minute, true},
		"two hours old":             {2 * time.Hour, false},
	} {
		t.Run(name, func(t *testing.T) {
			observation := ottawa()
			observation.ObservedAt = time.Now().Add(-report.age)
			service, err := atis.New(atis.ChannelsFunc(onAir), reporting(observation),
				&letters{}, atis.ServiceConfig{})
			require.NoError(t, err)

			broadcast, found, err := service.Current(context.Background(), "CYOW")
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, report.current, broadcast.Current())
			assert.Empty(t, broadcast.RunwayInUse, "nothing here says which runway is in use")
		})
	}
}

// A controller may say a field has no ATIS only when that is true. A source
// that could not be reached is an error, never "none published".
func TestASourceThatCannotBeReachedIsNotAFieldWithoutAnATIS(t *testing.T) {
	gone := errors.New("redis is gone")
	for name, source := range map[string]struct {
		channels atis.ChannelsFunc
		weather  contract.WeatherFunc
		letters  atis.Letters
	}{
		"the published channels": {
			func(context.Context, string) (contract.FrequencyHz, bool, error) { return 0, false, gone },
			reporting(ottawa()), &letters{},
		},
		"the weather": {
			onAir,
			func(context.Context, string) (contract.Observation, bool, error) {
				return contract.Observation{}, false, gone
			},
			&letters{},
		},
		"the letter": {onAir, reporting(ottawa()), &unreachableLetters{err: gone}},
	} {
		t.Run(name, func(t *testing.T) {
			service, err := atis.New(source.channels, source.weather, source.letters,
				atis.ServiceConfig{Now: func() time.Time { return noon }})
			require.NoError(t, err)

			broadcast, found, err := service.Current(context.Background(), "CYOW")
			require.ErrorIs(t, err, gone)
			assert.False(t, found)
			assert.False(t, broadcast.Current(), "no letter to hold a pilot to")
		})
	}
}

// An aircraft that is at no field has no ATIS to be asked about.
func TestNoFieldHasNoBroadcast(t *testing.T) {
	broadcast, found, err := serving(t, ottawa(), true, &letters{}).Current(context.Background(), "  ")
	require.NoError(t, err)
	assert.False(t, found)
	assert.Empty(t, broadcast)
}
