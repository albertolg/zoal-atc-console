package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CYOW 25: landing west-southwest.
var final25 = Final{Threshold: At(45.3232, -75.6484), CourseDeg: 250, ElevationFt: 374}

func TestTheGlidePathIsThreeDegreesToFiftyFeet(t *testing.T) {
	a := NewFinal(final25)
	assert.InDelta(t, 374+50, a.PathAltitudeFt(final25.Threshold), 1)
	tenOut := Destination(final25.Threshold, 70, 10)
	assert.InDelta(t, 374+50+10*FeetPerNM*math.Tan(GlideDeg*math.Pi/180), a.PathAltitudeFt(tenOut), 5)
	assert.InDelta(t, 3608, a.PathAltitudeFt(tenOut), 15, "about 3,200 feet above the field ten miles out")
}

func TestOnThePathTheRateIsThePaths(t *testing.T) {
	a := NewFinal(final25)
	at := Destination(final25.Threshold, 70, 6)
	on := State{Position: at, AltitudeFt: a.PathAltitudeFt(at), GroundspeedKts: 140}
	glide := a.Glide(on)
	assert.True(t, glide.HasAltitude)
	assert.InDelta(t, 374, glide.AltitudeFt, 1e-9)
	assert.InDelta(t, 140*FeetPerNM/60*math.Tan(GlideDeg*math.Pi/180), glide.VerticalSpeedFPM, 1, "about 740 fpm at 140 kt")
	high := a.Glide(State{Position: at, AltitudeFt: a.PathAltitudeFt(at) + 500, GroundspeedKts: 140})
	assert.InDelta(t, 1.5*glide.VerticalSpeedFPM, high.VerticalSpeedFPM, 1)
	low := a.Glide(State{Position: at, AltitudeFt: a.PathAltitudeFt(at) - 300, GroundspeedKts: 140})
	assert.Zero(t, low.VerticalSpeedFPM)
	assert.InDelta(t, a.PathAltitudeFt(at)-300, low.AltitudeFt, 1e-9, "holds until the path meets it")
}

func TestTheFinalInterceptsAndFliesDownToTheRunway(t *testing.T) {
	a := NewFinal(final25)
	// Ten miles out, two miles south of the centreline, heading the course.
	start := Destination(Destination(final25.Threshold, 70, 10), 160, 2)
	s := State{Position: start, AltitudeFt: a.PathAltitudeFt(start), HeadingDeg: 250, GroundspeedKts: 140}
	steer := a.Steer(s)
	assert.False(t, steer.Done)
	assert.InDelta(t, 295, steer.TrackDeg, 1, "two miles left of a 250 course: cut 45 degrees right, toward it")
	for i := 0; i < 600 && DistanceNM(s.Position, final25.Threshold) > 0.3; i++ {
		targets := Steering(a.Glide(s), a.Steer(s))
		s = Step(s, targets, a320, 1)
	}
	require.Less(t, DistanceNM(s.Position, final25.Threshold), 0.5, "reached the threshold")
	assert.Less(t, math.Abs(CrossTrackNM(a.now.Start, final25.Threshold, s.Position)), 0.1, "on the centreline")
	assert.InDelta(t, 374+50, s.AltitudeFt, 150, "on the path at the threshold")
	assert.True(t, a.Steer(State{OnGround: true}).Done)
}

// CYOW 07, the far end of 25: landing east-northeast.
var runway07 = Runway{Ident: "07", Threshold: Destination(final25.Threshold, 250, 1.65), CourseDeg: 70, ElevationFt: 374}

// lands flies a cleared approach from s until it is on the runway or the
// time runs out, and reports where it touched down.
func lands(t *testing.T, s State, runway Runway) *Flight {
	t.Helper()
	f := Airborne(s, a320)
	f.Approach(runway)
	f.now.LandingCleared = true
	advance(f, 1800, func(f *Flight) bool { return f.Phase != PhaseFinal })
	require.Equal(t, PhaseRollout, f.Phase, "touched down, at %v %.0f ft", f.State.Position, f.State.AltitudeFt)
	assert.Less(t, DistanceNM(f.State.Position, runway.Threshold), 1.5, "near the threshold")
	assert.InDelta(t, runway.CourseDeg, f.State.HeadingDeg, 10, "along the runway")
	return f
}

// The live finding (#1054): a visual approach to 07 cleared east of the
// field, heading away from it. The aircraft flew the runway course away for
// fifty minutes; it joins the final from behind it now.
func TestAnApproachClearedFromTheFarSideJoinsTheFinal(t *testing.T) {
	s := State{Position: Destination(runway07.Threshold, 70, 10), AltitudeFt: 3374, HeadingDeg: 57, GroundspeedKts: 250}
	lands(t, s, runway07)
}

func TestAnApproachClearedFromAbeamJoinsTheFinal(t *testing.T) {
	s := State{Position: Destination(final25.Threshold, 340, 5), AltitudeFt: 3000, HeadingDeg: 250, GroundspeedKts: 200}
	lands(t, s, Runway{Ident: "25", Threshold: final25.Threshold, CourseDeg: 250, ElevationFt: 374})
}

// Ahead of the threshold inside the cone there is no join: straight onto the
// final.
func TestAnApproachAheadOfTheThresholdTurnsStraightOn(t *testing.T) {
	a := NewFinal(final25)
	at := Destination(Destination(final25.Threshold, 70, 12), 160, 3)
	steer := a.Steer(State{Position: at, HeadingDeg: 250})
	assert.InDelta(t, 295, steer.TrackDeg, 1, "cutting onto the centreline, not to a join")
}

// CYYZ 05, from the field's own runway ends.
var cyyz05 = Runway{Ident: "05", Threshold: At(43.6741405, -79.6640579),
	CourseDeg: BearingDeg(At(43.6741405, -79.6640579), At(43.6951488, -79.633594)), ElevationFt: 541}

// The live finding: ACA112 cleared for the ILS to Toronto's 05 six miles out
// and a mile and a half right of the localizer. It was still 100 metres right
// over the threshold, touched down 76 metres off the centreline of a runway 61
// metres wide, and rolled out along the course that far off it.
func TestAFinalClearedOffTheLocalizerLandsOnTheCentreline(t *testing.T) {
	for _, dt := range []float64{1, 2} {
		start := Destination(Destination(cyyz05.Threshold, cyyz05.CourseDeg+180, 6), cyyz05.CourseDeg+90, 1.6)
		f := Airborne(State{Position: start, AltitudeFt: 2900, HeadingDeg: 12, GroundspeedKts: 140}, a320)
		f.Approach(cyyz05)
		f.now.LandingCleared = true
		end := Destination(cyyz05.Threshold, cyyz05.CourseDeg, 1)
		worst := 0.0
		for i := 0; i < 1200 && f.Phase != PhaseStopped; i++ {
			f.Advance(dt)
			if f.Phase == PhaseRollout || (f.Phase == PhaseFinal && AlongTrackNM(cyyz05.Threshold, end, f.State.Position) > -1) {
				worst = math.Max(worst, math.Abs(CrossTrackNM(cyyz05.Threshold, end, f.State.Position))*MetresPerNM)
			}
		}
		assert.Less(t, worst, 15.0, "inside the last mile and on the runway, within 15 m of the centreline (dt %v)", dt)
	}
}

// Landing a few metres off, the rollout steers back to the centreline rather
// than holding the course where the wheels met the pavement.
func TestTheRolloutTracksTheCentreline(t *testing.T) {
	f := &Flight{State: State{Position: Destination(cyyz05.Threshold, cyyz05.CourseDeg+90, 40/MetresPerNM),
		HeadingDeg: cyyz05.CourseDeg, GroundspeedKts: 140, AltitudeFt: 541, OnGround: true},
		Perf: a320, Phase: PhaseRollout, now: Progress{Runway: cyyz05}}
	advance(f, 120, func(f *Flight) bool { return f.Phase != PhaseRollout })
	end := Destination(cyyz05.Threshold, cyyz05.CourseDeg, 1)
	assert.Less(t, math.Abs(CrossTrackNM(cyyz05.Threshold, end, f.State.Position))*MetresPerNM, 5.0)
}

// Into Burbank SWA2304 flew the whole final about 100 feet under the glide
// path: within the band where the path's own rate was given, so it descended
// parallel to the path and touched down some 160 metres before runway 08's
// pavement began, where Tower read it as already off the runway. Below the
// path inside the band it now descends more shallowly and meets the path, and
// touches down beyond the threshold.
func TestAnArrivalBelowThePathMeetsItAndLandsOnTheRunway(t *testing.T) {
	runway25 := Runway{Ident: "25", Threshold: final25.Threshold, CourseDeg: 250, ElevationFt: 374}
	for _, below := range []float64{0, 60, 95, 120} {
		path := NewFinal(final25)
		start := Destination(final25.Threshold, 70, 4)
		f := Airborne(State{Position: start, AltitudeFt: path.PathAltitudeFt(start) - below, HeadingDeg: 250, GroundspeedKts: 140}, a320)
		f.Approach(runway25)
		f.now.LandingCleared = true
		advance(f, 600, func(f *Flight) bool { return f.Phase != PhaseFinal })
		require.Equal(t, PhaseRollout, f.Phase, "%v ft below: touched down", below)
		past := AlongTrackNM(path.now.Start, final25.Threshold, f.State.Position) - DistanceNM(path.now.Start, final25.Threshold)
		t.Logf("%v ft below the path: touched down %.0f m past the threshold", below, past*MetresPerNM)
		assert.Greater(t, past*MetresPerNM, 300.0, "%v ft below: touched down in the touchdown zone", below)
	}
}
