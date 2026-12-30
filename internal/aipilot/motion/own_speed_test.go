package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
		f := takenOff(icaoType, 36000)
		assert.False(t, f.State.OnGround, icaoType)
		assert.Less(t, f.State.AltitudeFt, SpeedLimitFt, icaoType)
		assert.InDelta(t, f.Perf.ClimbKts, f.State.GroundspeedKts, 1, "%s climbing below ten thousand", icaoType)
		flyFor(f, 2400)
		assert.InDelta(t, 36000, f.State.AltitudeFt, 1, icaoType)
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
	f := takenOff("E75L", 36000)
	f.Speed(230)
	flyFor(f, 2400)
	assert.InDelta(t, 230, f.State.IndicatedKts(), 1)
	f.Speed(0)
	flyFor(f, 600)
	assert.InDelta(t, f.Perf.CruiseKts, f.State.GroundspeedKts, 1)
}

// SWA4578 came down to Denver at 442 knots until it was 24 miles out at 13,565 feet,
// because nobody had given it a speed. It was then cleared for the approach, and flew
// through the final onto the parallel one.
func TestADescentSlowsWithAltitudeAndForTheLimit(t *testing.T) {
	f := Airborne(State{Position: At(39.0, -106.0), HeadingDeg: 64, GroundspeedKts: 442, AltitudeFt: 27000}, a320)
	f.KeepAirspeed()
	f.Altitude(9000)
	at := map[int]float64{}
	for f.State.AltitudeFt > 9001 {
		f.Advance(1)
		at[int(f.State.AltitudeFt/1000)] = f.State.GroundspeedKts
	}
	assert.InDelta(t, 388, at[21], 15, "as aircraft were recorded at each level")
	assert.InDelta(t, 348, at[15], 15)
	assert.InDelta(t, 331, at[13], 15)
	assert.InDelta(t, SpeedLimitKts, at[9], 2, "and slow by ten thousand feet, not after it")
}

func TestADescentThatStopsAboveTenThousandIsNotSlowedForTheLimit(t *testing.T) {
	f := Airborne(State{Position: At(39.0, -106.0), HeadingDeg: 64, GroundspeedKts: 330, AltitudeFt: 13000}, a320)
	f.Speed(0)
	f.Altitude(11000)
	flyFor(f, 300)
	assert.InDelta(t, trueKts(EnRouteIASKts, 11000), f.State.GroundspeedKts, 1)
}

func TestAnAircraftTakenOverSlowKeepsItsAirspeed(t *testing.T) {
	f := Airborne(State{Position: At(39.0, -106.0), HeadingDeg: 64, GroundspeedKts: 270, AltitudeFt: 14000}, a320)
	f.KeepAirspeed()
	flyFor(f, 60)
	assert.InDelta(t, 270, f.State.GroundspeedKts, 0.1, "the same where it is")
	restored, err := Restore(f.Snapshot(), &field{})
	require.NoError(t, err)
	restored.Altitude(11000)
	flyFor(restored, 300)
	assert.InDelta(t, 270*trueKts(1, 11000)/trueKts(1, 14000), restored.State.GroundspeedKts, 0.1, "and less lower down, on another console too")
}

// "Maintain 250 knots" at 17,000 feet was flown at 250 over the ground, which is 195 on
// the airspeed indicator. A pilot flies the airspeed, and the groundspeed falls with height.
func TestASpeedAssignedIsAnAirspeed(t *testing.T) {
	f := Airborne(State{Position: At(39.0, -106.0), HeadingDeg: 64, GroundspeedKts: 400, AltitudeFt: 17000}, a320)
	f.Speed(250)
	flyFor(f, 300)
	assert.InDelta(t, 325, f.State.GroundspeedKts, 3)
	f.Altitude(8000)
	flyFor(f, 600)
	assert.InDelta(t, 250, f.State.IndicatedKts(), 1)
	assert.InDelta(t, 281, f.State.GroundspeedKts, 3)
}

func TestAnAircraftTakenOverKeepsTheSpeedItHas(t *testing.T) {
	f := Airborne(State{Position: At(39.0, -106.0), HeadingDeg: 64, GroundspeedKts: 280, AltitudeFt: 12000}, a320)
	flyFor(f, 120)
	assert.InDelta(t, 280, f.State.GroundspeedKts, 1)
}
