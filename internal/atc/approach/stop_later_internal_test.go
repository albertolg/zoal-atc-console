package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// UAL1302 was told about SKW5866 at Denver when neither was going anywhere near the other's level.
// Later one was given 10,000 feet and the other 11,000, both on a heading of 200, a mile apart. The
// encounter was still open, so the descent was not stopped, though 12,000 was free from two minutes
// before. UAL1302 went down through the other's level (kden/14, 18:24:40).
func TestADescentIntoTrafficToldAboutBeforeIsStopped(t *testing.T) {
	stoppedAt := func(altitudeFt float64, toldAgo time.Duration, readBack bool, otherFt int) (string, State) {
		a := denver35R(39.75, -104.45, altitudeFt, 200, 300)
		a.input.World.Ownship.VerticalSpeedFpm = -1800
		a.m.levels = recordedLevels{}
		a.told(Assignment{AltitudeFt: 10000, HeadingDeg: 190, HeadingTrueDeg: 200})
		a.state.Assigned.ReadBack = readBack
		a.flying("SKW5866", 39.75, -104.43, float64(otherFt), 300, 200, otherFt)
		a.state.AlertedTracks, a.state.AlertedAt = []string{"SKW5866"}, a.input.Since().Add(-toldAgo)
		rec := &recorder{}
		outcome, _, err := a.m.safetyAlert(t.Context(), rec, a.state, a.input)
		require.NoError(t, err)
		for _, happened := range rec.Events {
			require.NoError(t, a.state.apply(happened))
		}
		if outcome.Transmission == nil {
			return "", a.state
		}
		return outcome.Transmission.Text, a.state
	}

	text, state := stoppedAt(14500, 5*time.Minute, true, 11000)
	assert.Contains(t, text, "traffic, ")
	assert.Contains(t, text, "descend and maintain one two thousand, expect lower")
	assert.Equal(t, 12000, state.Assigned.AltitudeFt)
	assert.Equal(t, 10000, state.WantedFt, "the rest is owed")

	for name, c := range map[string]struct {
		toldAgo  time.Duration
		readBack bool
		otherFt  int
	}{
		"told a moment ago":                     {20 * time.Second, true, 11000},
		"the descent is not read back yet":      {5 * time.Minute, false, 11000},
		"the other is a thousand feet below it": {5 * time.Minute, true, 9000},
	} {
		_, state := stoppedAt(14500, c.toldAgo, c.readBack, c.otherFt)
		assert.Equal(t, 10000, state.Assigned.AltitudeFt, name)
	}
}

// The two as they were at 18:22:18, both with one position. It works the pair through the one farther
// from the field, and that was UAL1302.
func TestUAL1302IsStoppedOverSKW5866(t *testing.T) {
	a := denver35R(39.8203, -104.3864, 15357, 207, 317)
	a.input.World.Ownship.VerticalSpeedFpm = -1800
	a.m.levels = recordedLevels{}
	a.told(Assignment{AltitudeFt: 10000, HeadingDeg: 200, HeadingTrueDeg: 208})
	a.flying("SKW5866", 39.8320, -104.3972, 11000, 295, 197, 11000)
	a.m.levels.(recordedLevels)["SKW5866"] = contract.LevelAssignment{FlightID: "SKW5866", AltitudeFt: 11000, Role: contract.RoleApproach, Station: a.input.Station.ID}
	a.state.AlertedTracks, a.state.AlertedAt = []string{"SKW5866"}, a.input.Since().Add(-350*time.Second)
	outcome, said, err := a.m.safetyAlert(t.Context(), &recorder{}, a.state, a.input)
	require.NoError(t, err)
	require.True(t, said)
	assert.Contains(t, outcome.Transmission.Text, "descend and maintain one two thousand, expect lower")
}

// Once stopped it is going to a level that meets nobody, and is not stopped again.
func TestOneStoppedLaterIsNotStoppedAgain(t *testing.T) {
	a := denver35R(39.75, -104.45, 14000, 200, 300)
	a.m.levels = recordedLevels{}
	a.told(Assignment{AltitudeFt: 12000, HeadingDeg: 190, HeadingTrueDeg: 200})
	a.state.WantedFt = 10000
	a.flying("SKW5866", 39.75, -104.43, 11000, 300, 200, 11000)
	a.state.AlertedTracks, a.state.AlertedAt = []string{"SKW5866"}, a.input.Since().Add(-5*time.Minute)
	outcome, said, err := a.m.safetyAlert(t.Context(), &recorder{}, a.state, a.input)
	require.NoError(t, err)
	assert.False(t, said)
	assert.Equal(t, (*contract.Transmission)(nil), outcome.Transmission)
}
