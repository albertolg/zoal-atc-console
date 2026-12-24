package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A landing as a cockpit draws it: the flare. Into San Diego on 28 November
// SWA3995 came down the glide path at 743 fpm, was at 530 fpm two seconds
// later and on the runway two seconds after that: a level-off capture at the
// fleet's eighth of a g began about eighteen feet up and was over in under
// two and a half seconds, between two of the traffic samples a cockpit draws
// from, so nothing on the screen flared. A jet flares from about forty feet
// over five or six seconds, the sink coming off and the nose coming up.
func TestALandingFlaresFromAboutFortyFeetOverSeveralSeconds(t *testing.T) {
	const dt = 0.25
	start := Destination(runway25.Threshold, runway25.CourseDeg+180, 3)
	f := Airborne(State{
		Position: start, AltitudeFt: 374 + 50 + 3*FeetPerNM*0.0524, HeadingDeg: runway25.CourseDeg,
		GroundspeedKts: a320.ApproachKts, Flaps: 1, Gear: 1,
	}, a320)
	f.Approach(runway25)
	f.now.LandingCleared = true

	var glideFPM, flareFt, touchdownFPM, pitchOnFinal, pitchAtTouchdown float64
	var flareAt, touchdownAt float64
	flaring := false
	for i := 0; i < int(600/dt) && f.Phase == PhaseFinal; i++ {
		prev := f.State
		f.Advance(dt)
		s := f.State
		height := prev.AltitudeFt - runway25.ElevationFt
		if height < 300 && height > 150 {
			glideFPM, pitchOnFinal = -prev.VerticalSpeedFPM, prev.PitchDeg
		}
		if !flaring && glideFPM > 0 && height < 150 && -prev.VerticalSpeedFPM < glideFPM-50 {
			flaring, flareFt, flareAt = true, height, float64(i)*dt
		}
		if s.OnGround && !prev.OnGround {
			touchdownFPM, pitchAtTouchdown, touchdownAt = -prev.VerticalSpeedFPM, prev.PitchDeg, float64(i)*dt
		}
	}
	require.Equal(t, PhaseRollout, f.Phase, "landed")
	require.True(t, flaring, "the sink came off before the runway")
	assert.Greater(t, glideFPM, 650.0, "a three-degree path at approach speed")
	assert.InDelta(t, 40, flareFt, 12, "the flare begins about forty feet up")
	assert.GreaterOrEqual(t, touchdownAt-flareAt, 4.5, "the flare lasts long enough to be seen")
	assert.Greater(t, touchdownFPM, 100.0, "a touchdown, not a float")
	assert.Less(t, touchdownFPM, 250.0, "flared: an airliner's ordinary touchdown")
	assert.Greater(t, pitchAtTouchdown, pitchOnFinal+2, "the nose comes up in the flare")
}
