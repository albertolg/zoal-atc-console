package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stand facing north: the lead-in runs 60 m back south to the taxiway,
// which runs east-west. Pushed to taxi east, the aircraft is swung onto the
// taxiway tail first, westward, and ends on its line facing east with the
// lead-in ahead of its nose, having never turned round at the gate.
func TestAPushbackEndsOnTheTaxiwayFacingTheWayItWillTaxi(t *testing.T) {
	stand := At(43.68, -79.61)
	joint := metres(stand, 180, 60)
	f := Parked(stand, 0, 569, a320)
	f.Pushback([]Point{stand, joint}, 90)
	require.Equal(t, PhasePushback, f.Phase)

	var widest float64
	for i := 0; i < 600 && f.Phase == PhasePushback; i++ {
		f.Advance(0.5)
		if f.Phase == PhasePushback {
			assert.True(t, f.State.Backward)
			assert.InDelta(t, PushKts, f.State.GroundspeedKts, 0.01)
		}
		// Never more than a little off the lead-in or the taxiway: the
		// swing cuts the corner between them and nothing more.
		lead := abs(CrossTrackNM(stand, joint, f.State.Position) * MetresPerNM)
		taxiway := abs(CrossTrackNM(joint, metres(joint, 270, 100), f.State.Position) * MetresPerNM)
		widest = max(widest, min(lead, taxiway))
		// Never nose toward the taxiway, which is turning round.
		assert.Greater(t, 120.0, abs(AngleDiff(0, f.State.HeadingDeg))+0.0001, "heading %v", f.State.HeadingDeg)
	}
	require.Equal(t, PhaseStopped, f.Phase, "the push ends")
	assert.Less(t, abs(CrossTrackNM(joint, metres(joint, 270, 100), f.State.Position)*MetresPerNM), 0.5,
		"on the taxiway's line")
	beyond := DistanceNM(joint, f.State.Position) * MetresPerNM
	assert.InDelta(t, 270, BearingDeg(joint, f.State.Position), 1, "tail first along the taxiway")
	assert.LessOrEqual(t, beyond, PushSwingM)
	assert.InDelta(t, 90, f.State.HeadingDeg, 0.01)
	assert.Zero(t, f.State.GroundspeedKts)
	assert.False(t, f.State.Backward)
	assert.Less(t, widest, 5.0)

	// The taxi that follows starts ahead of the nose.
	f.Taxi([]Point{joint, metres(joint, 90, 300)}, nil)
	f.Advance(1)
	assert.InDelta(t, 90, f.State.HeadingDeg, 1)
}

// A pushed aircraft moves the way its tail points. Out of San Diego's gate 13
// the push ran straight along the lead-in while the nose was swung 117
// degrees over its last 30 m, so the aircraft slid sideways across the apron
// and the cockpit drew it lurching; the heading also snapped at the end of a
// short push. Here it rolls round arcs: its heading is the reverse of the way
// it moved, within the chord of one step, and turns a few degrees a step.
func TestAPushedAircraftMovesTheWayItsTailPoints(t *testing.T) {
	gate, joint := At(32.733696, -117.197931), At(32.733828, -117.197043)
	stand := At(43.68, -79.61)
	for name, push := range map[string]struct {
		route         []Point
		start, facing float64
	}{
		"San Diego gate 13":          {[]Point{gate, joint}, 260, 17.4},
		"a stand not on its lead-in": {[]Point{gate, joint}, 240, 17.4},
		"a lead-in with a bend":      {[]Point{stand, metres(stand, 180, 30), metres(metres(stand, 180, 30), 220, 40)}, 0, 90},
		"a short lead-in":            {[]Point{stand, metres(stand, 180, 15)}, 0, 90},
	} {
		t.Run(name, func(t *testing.T) {
			f := Parked(push.route[0], push.start, 0, a320)
			f.Pushback(push.route, push.facing)
			previous := f.State
			for i := 0; i < 2000 && f.Phase == PhasePushback; i++ {
				f.Advance(0.5)
				assert.Less(t, abs(AngleDiff(previous.HeadingDeg, f.State.HeadingDeg)), 4.5, "a step's turn")
				if f.Phase == PhasePushback && DistanceNM(previous.Position, f.State.Position)*MetresPerNM > 0.3 {
					moved := BearingDeg(previous.Position, f.State.Position)
					assert.Less(t, abs(AngleDiff(moved, Wrap360(f.State.HeadingDeg+180))), 3.0, "sliding sideways")
				}
				previous = f.State
			}
			require.Equal(t, PhaseStopped, f.Phase)
			assert.InDelta(t, push.facing, f.State.HeadingDeg, 0.01)
		})
	}
}

func TestAHeldPushWaits(t *testing.T) {
	stand := At(43.68, -79.61)
	f := Parked(stand, 0, 569, a320)
	f.Pushback([]Point{stand, metres(stand, 180, 60)}, 90)
	f.now.Paused = true
	f.Advance(10)
	assert.Equal(t, stand, f.State.Position)
}
