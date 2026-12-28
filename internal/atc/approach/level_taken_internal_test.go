package approach

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// flying puts another arrival into the picture as it was recorded, with the level given it.
func (a *flownOn) flying(id string, latitude, longitude, altitudeFt, knots, track float64, givenFt int) {
	a.near(id, latitude, longitude, givenFt)
	other := &a.input.World.Tracks[len(a.input.World.Tracks)-1]
	other.AltitudeFtMSL, other.GroundspeedKts, other.GroundTrackDeg = altitudeFt, knots, track
}

func (a *flownOn) climbedOver(t *testing.T, feetAt float64) int {
	t.Helper()
	level, _ := a.m.resolution(t.Context(), a.input, encounter{FeetAt: feetAt})
	return level
}

// SKW5634 was climbed over traffic to 10,000 feet at a simulated Denver, where SWA2896 was
// going, 5 miles away, and UAL1716 already was. It met UAL1716 there at 0.15 miles.
func TestAClimbForTrafficGoesToALevelThatIsNobodys(t *testing.T) {
	a := denverArrival("26", 39.709745, -104.367645, 9500, 22.2, 210)
	assert.Equal(t, 10000, a.climbedOver(t, 8434))
	a.flying("SWA2896", 39.785918, -104.372919, 11000, 450, 23.6, 10000)
	assert.Equal(t, 12000, a.climbedOver(t, 8434))

	a.m.levels.(recordedLevels)["own"] = contract.LevelAssignment{FlightID: "own", AltitudeFt: 10000, Role: contract.RoleApproach, Station: "KDEN_APP"}
	assert.Equal(t, 10000, a.climbedOver(t, 8434), "one it was given already is its own")
	delete(a.m.levels.(recordedLevels), "own")

	a.flying("SKW4741", 39.875272, -104.384061, 12000, 170, 270.7, 13000)
	assert.Equal(t, 10000, a.climbedOver(t, 8434), "every level is somebody's, and the climb is given all the same")
}

// VOI760 and SWA3967 were both climbed to 10,000 for traffic at 9,000, half a minute apart,
// and met there at 0.23 miles. SKW5634 was at 10,000 as well, 8 miles away.
func TestAnArrivalClimbedOffItsLevelGoesToOneThatIsNobodys(t *testing.T) {
	climbed := func(givenFt int) int {
		a := denverArrival("26", 39.958763, -104.375335, 9000, 82.3, 210)
		a.told(Assignment{AltitudeFt: 9000, HeadingDeg: 75, HeadingTrueDeg: 82.3})
		a.state.Vectoring = &Vectoring{Runway: "26", Ident: "I26", AltitudeFt: 9000, Visual: true}
		a.flying("SKW4692", 39.947416, -104.022762, 9000, 210, 265.4, 9000)
		a.m.levels.(recordedLevels)["own"] = contract.LevelAssignment{FlightID: "own", AltitudeFt: 9000, Role: contract.RoleApproach, Station: "KDEN_APP"}
		if givenFt > 0 {
			a.flying("SKW5634", 39.830434, -104.4525, float64(givenFt), 170, 102.2, givenFt)
		}
		a.m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return []contract.StationView{a.input.Station}, nil
		})
		level, climbs := a.m.climbFromLevel(t.Context(), a.state, a.input, a.m.others(t.Context(), a.input)[0])
		require.True(t, climbs)
		return level
	}
	assert.Equal(t, 10000, climbed(0))
	assert.Equal(t, 11000, climbed(10000))
}

// UAL1311, descending to 9,000, was stopped at 10,000 for traffic. SKW420X was level there
// 12 miles ahead, and they met at 0.16 miles.
func TestADescentIsStoppedShortAtALevelThatIsNobodys(t *testing.T) {
	a := denverArrival("26", 39.44107, -104.435816, 13926, 272.1, 250)
	assert.Equal(t, 10000, a.m.stopApart(t.Context(), a.input, 10000))
	a.flying("SKW420X", 39.428115, -104.701328, 10000, 210, 162.3, 10000)
	a.flying("SWA1645", 39.650147, -104.698897, 10033, 170, 0.5, 11000)
	assert.Equal(t, 12000, a.m.stopApart(t.Context(), a.input, 10000))
	// UAL330 at 11,100: the next level up is not short enough of where it is.
	a.input.World.Ownship.AltitudeFtMSL = 11097
	assert.Equal(t, 10000, a.m.stopApart(t.Context(), a.input, 10000))
}
