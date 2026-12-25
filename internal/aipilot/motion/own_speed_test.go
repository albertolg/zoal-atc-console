package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// takenOff is an aircraft off the runway and climbing to a level.
func takenOff(icaoType string, clearedFt float64) *Flight {
	f := Parked(runway25.Threshold, runway25.CourseDeg, runway25.ElevationFt, PerformanceOf(icaoType))
	f.LineUp(runway25)
	flyFor(f, 120)
	f.TakeOff(runway25, clearedFt)
	flyFor(f, 120)
	return f
}

// The climb speed is the aircraft's own, not one a controller assigned. It
// used to be kept as if it were, and every departure flew all the way to its
// destination at it.
func TestADepartureClimbsAtItsClimbSpeedThenCruises(t *testing.T) {
	for _, icaoType := range []string{"E75L", "DH8D", "B738"} {
		f := takenOff(icaoType, 24000)
		assert.False(t, f.State.OnGround, icaoType)
		assert.Less(t, f.State.AltitudeFt, SpeedLimitFt, icaoType)
		assert.InDelta(t, f.Perf.ClimbKts, f.State.GroundspeedKts, 1, "%s climbing below ten thousand", icaoType)
		flyFor(f, 1500)
		assert.InDelta(t, 24000, f.State.AltitudeFt, 1, icaoType)
		assert.InDelta(t, f.Perf.CruiseKts, f.State.GroundspeedKts, 1, "%s at its level", icaoType)
	}
}

func TestADepartureLevelBelowTenThousandKeepsTheSpeedLimit(t *testing.T) {
	f := takenOff("E75L", 6000)
	flyFor(f, 600)
	assert.InDelta(t, 6000, f.State.AltitudeFt, 1)
	assert.InDelta(t, SpeedLimitKts, f.State.GroundspeedKts, 1)
}

func TestASpeedAssignedToADepartureIsHeldUntilItIsResumed(t *testing.T) {
	f := takenOff("E75L", 24000)
	f.Speed(230)
	flyFor(f, 1500)
	assert.InDelta(t, 230, f.State.GroundspeedKts, 1)
	f.Speed(0)
	flyFor(f, 600)
	assert.InDelta(t, f.Perf.CruiseKts, f.State.GroundspeedKts, 1)
}
