package motion

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A flight as a cockpit draws it (#1127): it rotates and climbs nose up, rolls
// into its turns, raises its gear and flaps climbing away, puts them down on
// the final, flares nose up and lands with its spoilers out. Before, it was
// drawn wings level and nose level throughout, landed clean, and its gear
// followed 190 knots of groundspeed. Nothing moves faster than it does.
func TestAFlightLooksLikeItFlies(t *testing.T) {
	const dt = 0.25
	stand := Destination(runway25.Threshold, 340, 0.4)
	hold := Destination(runway25.Threshold, 340, 0.1)
	f := Parked(stand, 160, 374, a320)
	assert.Equal(t, 1.0, f.State.Gear, "parked with the gear down, from the start")
	assert.Zero(t, f.State.Flaps)
	assert.Zero(t, f.State.Thrust)

	fly := func(seconds float64, until func() bool) {
		t.Helper()
		for i := 0; i < int(seconds/dt) && (until == nil || !until()); i++ {
			prev := f.State
			f.Advance(dt)
			s := f.State
			require.LessOrEqual(t, math.Abs(s.PitchDeg-prev.PitchDeg), PitchRateDegPerSec*dt+1e-9, "pitch, %s", f.Phase)
			require.LessOrEqual(t, math.Abs(s.Gear-prev.Gear), GearPerSec*dt+1e-9, "gear, %s", f.Phase)
			require.LessOrEqual(t, math.Abs(s.Flaps-prev.Flaps), FlapsPerSec*dt+1e-9, "flaps, %s", f.Phase)
			require.LessOrEqual(t, math.Abs(s.Thrust-prev.Thrust), ThrustPerSec*dt+1e-9, "thrust, %s", f.Phase)
			require.LessOrEqual(t, math.Abs(s.RollDeg-prev.RollDeg), 2*RollRateDegPerSec*dt+1e-9, "roll %.1f to %.1f in one step, %s", prev.RollDeg, s.RollDeg, f.Phase)
		}
	}

	f.Taxi([]Point{hold, runway25.Threshold}, []Point{hold})
	fly(600, func() bool { return f.Holding() })
	assert.InDelta(t, TakeoffFlaps, f.State.Flaps, 1e-9, "taxied out with take-off flaps")
	f.LineUp(runway25)
	fly(600, func() bool { return f.Phase == PhaseLinedUp })
	f.TakeOff(runway25, 6000)
	fly(200, func() bool { return f.Phase == PhaseAirborne })
	assert.Greater(t, f.State.Thrust, 0.9, "take-off thrust")
	fly(6, nil)
	assert.Greater(t, f.State.PitchDeg, 8.0, "rotated to the climb attitude")
	assert.Equal(t, 1.0, f.State.Gear, "gear still down at %.0f ft", f.State.AltitudeFt-374)
	fly(60, nil)
	assert.Zero(t, f.State.Gear, "gear up climbing away")
	fly(600, func() bool { return f.State.AltitudeFt == 6000 && f.State.VerticalSpeedFPM == 0 })
	fly(30, nil)
	assert.Zero(t, f.State.Flaps, "clean at 250 knots")
	assert.InDelta(t, CleanAlphaDeg, f.State.PitchDeg, 0.5, "level, a little nose up")
	assert.InDelta(t, 0.6, f.State.Thrust, 1e-9)

	f.Heading(70)
	fly(10, nil)
	bank := deg(math.Atan(f.State.GroundspeedKts * mpsPerKt * rad(f.State.TurnRateDegPerSec) / gravityMPS2))
	assert.Greater(t, math.Abs(f.State.RollDeg), 20.0, "banked into the turn")
	assert.Equal(t, math.Signbit(f.State.TurnRateDegPerSec), math.Signbit(f.State.RollDeg), "toward the side it turns")
	assert.InDelta(t, bank, f.State.RollDeg, 0.5, "the bank its turn rate needs")
	assert.LessOrEqual(t, math.Abs(f.State.RollDeg), MaxBankDeg+0.5, "never past the bank limit")
	fly(300, nil)
	assert.InDelta(t, 0, f.State.RollDeg, 1e-9, "wings level on the heading")

	f.Altitude(3000)
	f.Speed(160)
	fly(300, nil)
	f.Approach(runway25)
	f.now.LandingCleared = true
	var flare, finalPitch float64
	fly(1800, func() bool {
		h := f.State.AltitudeFt - 374
		if h < 1000 && h > 500 {
			finalPitch = f.State.PitchDeg
			assert.Equal(t, 1.0, f.State.Gear, "gear down on the final")
			assert.Equal(t, 1.0, f.State.Flaps, "full flaps on the final")
		}
		if f.Phase == PhaseFinal && h < 5 {
			flare = f.State.PitchDeg
		}
		return f.Phase != PhaseFinal
	})
	require.Equal(t, PhaseRollout, f.Phase)
	assert.InDelta(t, 3, finalPitch, 1, "about three degrees nose up on a three-degree path")
	assert.Greater(t, flare, finalPitch+1.5, "nose up in the flare")
	fly(5, nil)
	assert.Equal(t, 1.0, f.State.Speedbrake, "spoilers out on the rollout")
	assert.Zero(t, f.State.Thrust)
	fly(60, func() bool { return f.Phase != PhaseRollout })
	fly(15, nil)
	assert.Zero(t, f.State.PitchDeg, "nose down on the runway")
	assert.Zero(t, f.State.Flaps, "flaps up taxiing in")
}

// A flight snapshotted before attitude existed is restored as it would be
// drawn, rather than lowering its gear on the stand.
func TestAnUndressedSnapshotIsSettledNotAnimated(t *testing.T) {
	f := Parked(Destination(runway25.Threshold, 340, 0.4), 160, 374, a320)
	snap := f.Snapshot()
	snap.Dressed, snap.State.Gear = false, 0
	body, err := json.Marshal(snap)
	require.NoError(t, err)
	var old Snapshot
	require.NoError(t, json.Unmarshal(body, &old))
	g, err := Restore(old, nil)
	require.NoError(t, err)
	g.Advance(0.25)
	assert.Equal(t, 1.0, g.State.Gear)
}
