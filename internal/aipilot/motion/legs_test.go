package motion

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fly steps an aircraft through a steerer until it is done or runs out of
// time, and reports where it ended.
func fly(t *testing.T, g Steerer, s State, seconds float64) (State, bool) {
	t.Helper()
	for elapsed := 0.0; elapsed < seconds; elapsed++ {
		steer := g.Steer(s)
		if steer.Done {
			return s, true
		}
		s = Step(s, Steering(Targets{AltitudeFt: 10000, HasAltitude: true}, steer), a320, 1)
	}
	return s, false
}

func TestDirectToAFix(t *testing.T) {
	fix := At(45.5, -75)
	s := State{Position: At(45, -75.5), AltitudeFt: 5000, HeadingDeg: 270, GroundspeedKts: 250}
	steer := NewLeg(Leg{Path: "DF", Fix: fix, HasFix: true}, s.Position).Steer(s)
	assert.InDelta(t, BearingDeg(s.Position, fix), steer.TrackDeg, 1e-6)
	assert.False(t, steer.Done)
	assert.Zero(t, steer.SpeedKts)
	end, done := fly(t, NewLeg(Leg{Path: "DF", Fix: fix, HasFix: true}, s.Position), s, 1200)
	require.True(t, done)
	assert.LessOrEqual(t, DistanceNM(end.Position, fix), FixPassedNM+0.1)
}

func TestTrackToAFixCutsBackOntoTheCourse(t *testing.T) {
	from, fix := At(45, -75), At(45.5, -75) // a northbound leg
	right := State{Position: Destination(At(45.1, -75), 90, 1), HeadingDeg: 0, GroundspeedKts: 250, AltitudeFt: 5000}
	steer := NewLeg(Leg{Path: "TF", Fix: fix, HasFix: true}, from).Steer(right)
	assert.InDelta(t, 330, steer.TrackDeg, 0.5, "a mile right of a northbound course: cut 30 degrees left")
	far := State{Position: Destination(At(45.1, -75), 270, 5), HeadingDeg: 0, GroundspeedKts: 250, AltitudeFt: 5000}
	assert.InDelta(t, 45, NewLeg(Leg{Path: "TF", Fix: fix, HasFix: true}, from).Steer(far).TrackDeg, 0.5, "capped at 45")
	end, done := fly(t, NewLeg(Leg{Path: "TF", Fix: fix, HasFix: true}, from), right, 1200)
	require.True(t, done)
	assert.Less(t, DistanceNM(end.Position, fix), 1.0)
	past := State{Position: Destination(At(45.6, -75), 90, 2), AltitudeFt: 5000, GroundspeedKts: 250}
	assert.True(t, NewLeg(Leg{Path: "TF", Fix: fix, HasFix: true}, from).Steer(past).Done, "abeam or past the fix is done")
}

func TestCourseToAFix(t *testing.T) {
	fix := At(45.5, -75)
	s := State{Position: Destination(fix, 180, 10), AltitudeFt: 5000, HeadingDeg: 0, GroundspeedKts: 250}
	steer := NewLeg(Leg{Path: "CF", Fix: fix, HasFix: true, CourseDeg: 0}, s.Position).Steer(s)
	assert.InDelta(t, 0, Wrap360(steer.TrackDeg+0.5)-0.5, 0.5, "on the inbound course already")
}

func TestCourseToAnAltitude(t *testing.T) {
	g := NewLeg(Leg{Path: "VA", CourseDeg: 250, AltitudeFt: 1500}, At(45, -75))
	low := g.Steer(State{AltitudeFt: 800})
	assert.InDelta(t, 250, low.TrackDeg, 1e-9)
	assert.False(t, low.Done)
	assert.True(t, g.Steer(State{AltitudeFt: 1460}).Done)
	assert.True(t, NewLeg(Leg{Path: "CA", CourseDeg: 70, AltitudeFt: 1000}, At(45, -75)).Steer(State{AltitudeFt: 1200}).Done)
}

func TestAManualTerminationIsNeverDone(t *testing.T) {
	g := NewLeg(Leg{Path: "VM", CourseDeg: 90}, At(45, -75))
	for _, alt := range []float64{0, 5000, 40000} {
		steer := g.Steer(State{AltitudeFt: alt})
		assert.False(t, steer.Done)
		assert.InDelta(t, 90, steer.TrackDeg, 1e-9)
	}
}

func TestAHoldGoesRoundAndAHoldToFixEnds(t *testing.T) {
	fix := At(45.5, -75)
	s := State{Position: Destination(fix, 180, 8), AltitudeFt: 5000, HeadingDeg: 0, GroundspeedKts: 210}
	_, done := fly(t, NewLeg(Leg{Path: "HF", Fix: fix, HasFix: true, CourseDeg: 0}, s.Position), s, 1800)
	assert.True(t, done, "once round the racetrack and back at the fix")
	hm := NewLeg(Leg{Path: "HM", Fix: fix, HasFix: true, CourseDeg: 0}, s.Position)
	_, done = fly(t, hm, s, 1800)
	assert.False(t, done, "a hold to manual termination goes on")
}

func TestUnknownPathsAndMissingFixes(t *testing.T) {
	fix := At(45.5, -75)
	s := State{Position: At(45, -75), AltitudeFt: 5000}
	assert.InDelta(t, 0, Wrap360(NewLeg(Leg{Path: "RF", Fix: fix, HasFix: true}, s.Position).Steer(s).TrackDeg+0.5)-0.5, 0.5, "flown as TF")
	steer := NewLeg(Leg{Path: "PI", CourseDeg: 120}, s.Position).Steer(s)
	assert.InDelta(t, 120, steer.TrackDeg, 1e-9, "flown as VM")
	assert.False(t, steer.Done)
	assert.True(t, NewLeg(Leg{Path: "TF", CourseDeg: 45}, s.Position).Steer(s).Done, "a fix leg with no fix")
}
