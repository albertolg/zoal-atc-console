package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// besideParallel is a US field landing 08R and, while parallel says so, 08L to
// the left of it, which has 08R joined at 4,000 feet and not 3,000. The arrival
// is identified where world has it.
func besideParallel(t *testing.T, world contract.WorldView, parallel *bool, terrain contract.Terrain, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	deps := at08R(&speaking{turns: append([]judgementStub{{Intent: "check_in", Confidence: 0.95}}, turns...)}, usField(ils08R), threshold08R)
	deps.Terrain = terrain
	deps.Surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "CYOW", Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{threshold08R, farEnd()}}, parallelTo08R("08L", 1)}}, true, nil
	})
	deps.Field = contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		if *parallel {
			return contract.RunwayInUse{Runway: "08R", Arrivals: []string{"08R", "08L"}}, true, nil
		}
		return contract.RunwayInUse{Runway: "08R", Arrivals: []string{"08R"}}, true, nil
	})
	return placedAndCheckedIn(t, deps, world)
}

func seenAt(t *testing.T, h *scenario.Harness, world contract.WorldView) atcruntime.Result {
	t.Helper()
	result, err := h.Advance(flown).World(world).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result
}

// goneAround is an arrival off the end of 08R after a go-around, climbing out
// below where the final is joined.
func goneAround() contract.WorldView { return relativeTo(-5, 0, trueCourse08R, 2900) }

// inTheWay puts traffic beside goneAround, going the way it is turned, at the
// altitude 08R is joined at.
func inTheWay() contract.WorldView {
	return withArrival(goneAround(), "level", -5, 1, trueCourse08R+180, 4000)
}

// At a simulated O'Hare two arrivals to 27C, joined at 5,000 feet, went around
// and were given a heading alone. They flew it at 4,000, among the arrivals to
// 27R and 28C.
func TestAnArrivalBelowTheJoinIsClimbedToItWithTheFirstVector(t *testing.T) {
	parallel := true
	h := besideParallel(t, goneAround(), &parallel, nil)

	first := seenAt(t, h, goneAround())

	require.NotNil(t, first.Transmission)
	assert.Regexp(t, `heading [a-z ]+, climb and maintain four thousand, vector for visual approach`, first.Transmission.Text)
	assert.Equal(t, 4000, approachState(t, h).Assigned.AltitudeFt)
}

// The climb is held to the check a descent is. With traffic in the way the
// heading is given alone, and the climb as soon as it is clear.
func TestAClimbToTheJoinWaitsForTraffic(t *testing.T) {
	parallel := true
	h := besideParallel(t, inTheWay(), &parallel, nil)

	first := seenAt(t, h, inTheWay())
	require.NotNil(t, first.Transmission)
	assert.Contains(t, first.Transmission.Text, "vector for visual approach")
	assert.NotContains(t, first.Transmission.Text, "climb")
	assert.NotContains(t, first.Transmission.Text, "maintain")

	clear := seenAt(t, h, relativeTo(-3, 5, trueCourse08R+180, 2900))
	require.NotNil(t, clear.Transmission)
	assert.Equal(t, "TEST123, climb and maintain four thousand.", clear.Transmission.Text)

	again := seenAt(t, h, relativeTo(2, 5, trueCourse08R+180, 3900))
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "maintain", "said twice")
	}
}

// Already on vectors and level at the altitude the final was joined at, when
// the field starts landing on the parallel as well.
func TestAnArrivalOnVectorsLeftBelowTheJoinIsClimbedToIt(t *testing.T) {
	parallel := false
	h := besideParallel(t, relativeTo(-10, 5, trueCourse08R+180, 6000), &parallel, nil)
	seenAt(t, h, relativeTo(-8, 5, trueCourse08R+180, 5000))
	state := approachState(t, h)
	require.NotNil(t, state.Vectoring)
	require.Equal(t, 3000, state.Assigned.AltitudeFt)

	level := relativeTo(0, 5, trueCourse08R+180, 3000)
	if quiet := seenAt(t, h, level); quiet.Transmission != nil {
		require.NotContains(t, quiet.Transmission.Text, "climb", "where it is to be")
	}
	parallel = true
	climbed := seenAt(t, h, relativeTo(3, 5, trueCourse08R+180, 3000))

	require.NotNil(t, climbed.Transmission)
	assert.Contains(t, climbed.Transmission.Text, "climb and maintain four thousand")
}

// The ground along the vector is above the join: that is the level given, and
// never the join under it.
func TestAClimbToTheJoinIsNoLowerThanTheGroundAllows(t *testing.T) {
	parallel := true
	above := relativeTo(-5, 0, trueCourse08R, 3600)
	h := besideParallel(t, above, &parallel, level(4600, contract.TerrainMesh))

	first := seenAt(t, h, above)

	require.NotNil(t, first.Transmission)
	assert.Contains(t, first.Transmission.Text, "climb and maintain four thousand six hundred")
	assert.GreaterOrEqual(t, approachState(t, h).Assigned.AltitudeFt, 4600)
}

// Climbed to the join, it is still brought round and cleared for the approach.
func TestAnArrivalClimbedToTheJoinIsTurnedIn(t *testing.T) {
	parallel := true
	h := besideParallel(t, goneAround(), &parallel, nil)

	world := goneAround()
	heading, target := world.Ownship.HeadingDeg, world.Ownship.AltitudeFtMSL
	var said []string
	for step := 0; step < 25*6 && approachState(t, h).Approach == nil; step++ {
		world.Ownship.AltitudeFtMSL = max(world.Ownship.AltitudeFtMSL, min(target, world.Ownship.AltitudeFtMSL+300))
		var heard atcruntime.Result
		world, heard = tenSecondsOn(t, h, world, heading, target)
		if heard.Transmission != nil {
			require.NoError(t, h.Played(context.Background()))
			said = append(said, heard.Transmission.Text)
		}
		if assigned := approachState(t, h).Assigned; assigned != nil && assigned.HeadingTrueDeg > 0 {
			heading, target = assigned.HeadingTrueDeg, float64(assigned.AltitudeFt)
		}
	}

	require.NotEmpty(t, said)
	assert.Contains(t, said[0], "climb and maintain four thousand")
	assert.Contains(t, said[len(said)-1], "maintain four thousand until established on the localizer, cleared ILS runway zero eight right approach", "%q", said)
	assert.NotContains(t, strings.Join(said[1:], " "), "climb", "said twice")
	assert.InDelta(t, 4000, world.Ownship.AltitudeFtMSL, 1)
}

// An aircraft in distress is not climbed to keep it from the others.
func TestAnAircraftInDistressIsNotClimbedToTheJoin(t *testing.T) {
	parallel := true
	h := besideParallel(t, goneAround(), &parallel, nil,
		judgementStub{Intent: "distress", Confidence: 0.98, Slots: map[string]string{"runway": "08R", "problem": "engine failure"}})

	answered := pilotSays(t, h, "mayday mayday, engine failure, request runway zero eight right")
	assert.Contains(t, answered, "heading")
	assert.NotContains(t, answered, "climb")

	if later := seenAt(t, h, relativeTo(-3, 5, trueCourse08R+180, 2900)); later.Transmission != nil {
		assert.NotContains(t, later.Transmission.Text, "climb")
	}
}
