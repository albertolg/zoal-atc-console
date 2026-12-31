package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// At a simulated Denver DAL1113 and FFT2350 stood three metres apart on Papa, going the same
// way in. DAL1113 turned on the spot and rolled, and for a moment it was coming the other way.
// Each gave way to the other, and gave back its whole taxi. DAL1113 was gone a minute later.
// FFT2350 stood there for another fifty, refused in turn by aircraft two kilometres off, with
// up to ten landed aircraft behind it. These are their positions.
func TestTwoThatGiveWayToEachOtherKeepTheirTaxis(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	frontier, delta := denverFor(t, "FFT2350", "Gate B55", &inUse, zones), denverFor(t, "DAL1113", "AE2", &inUse, zones)
	issuedTaxi(t, frontier, standing(39.852494, -104.643609, 1))
	ahead := func() bool { return holds(t, zones, "FFT2350", "n614", "n391") }
	issuedTaxi(t, delta, standing(39.85253, -104.64356, 205))
	require.True(t, ahead())

	turning := stopped("DAL1113", 39.85248, -104.64364, scenarioNow)
	turning.Motion, turning.GroundspeedKts, turning.GroundTrackDeg = contract.MotionMoving, 5, 249
	held := tick(t, frontier, standing(39.852494, -104.643609, 1, turning))
	require.NotNil(t, held.Transmission)
	heard(t, frontier, held.Transmission.ID)
	require.NotEmpty(t, groundState(t, frontier).RampHeld, "it gives way")
	assert.True(t, ahead(), "DAL1113 has all of its own route")

	tick(t, delta, standing(39.85248, -104.64364, 249, stopped("FFT2350", 39.852494, -104.643609, scenarioNow)))
	assert.Empty(t, groundState(t, delta).RampHeld, "FFT2350 is still in line the same way")

	gone := clearForLongEnough(t, frontier, standing(39.852494, -104.643609, 1))
	require.NotNil(t, gone.Transmission)
	assert.Contains(t, gone.Transmission.Text, "continue taxi")
}

// Keeping the pavement must not lock two aircraft. One with a taxi of its own may still wait
// for another's pavement further on. Where it has not moved for as long as this one waits,
// the pavement goes back whatever it holds.
func TestPavementKeptWhileGivingWayIsGivenBackToOneThatDoesNotMove(t *testing.T) {
	zones := newAuthority()
	h := rampGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "Gate 1"}), zones)
	h.World(onRamp("sw", "w", 0))
	_, err := h.Pilot(t.Context(), "ground, taxi to gate one")
	require.NoError(t, err)
	// The other has the lane eastward from where it stands.
	zones.give(rampZone("jza780", "l1", "e"))
	needs := rampZone("jza780", "l1", "w")
	needs.Until = scenarioNow.Add(time.Hour)
	refused := func() bool {
		reservation, err := zones.Reserve(t.Context(), []contract.SurfaceZone{needs})
		require.NoError(t, err)
		return !reservation.Granted
	}

	facing := func(now time.Time) contract.WorldView {
		return onRamp("w", "l1", 0, rampAircraft("jza780", "CRJ7", "l1", "l1", 0, now))
	}
	tick(t, h, facing(scenarioNow))
	require.NotEmpty(t, groundState(t, h).RampHeld)
	require.True(t, refused(), "it has a way on, so this one keeps its own")

	h.Advance(10 * time.Minute)
	tick(t, h, facing(scenarioNow.Add(10*time.Minute)))
	assert.False(t, refused(), "two that wait for each other: this one lets go")
}

func tick(t *testing.T, h *scenario.Harness, view contract.WorldView) atcruntime.Result {
	t.Helper()
	outcome, err := h.World(view).WorldChanged(t.Context(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return outcome
}
