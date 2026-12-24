package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

var a320 = Performance{RotateKts: 150, ClimbKts: 250, CruiseKts: 450, ApproachKts: 140, ClimbFPM: 2000, DescentFPM: 1800}

func TestStepRollsIntoATurnTheShortWayAndOutOnTheTrack(t *testing.T) {
	s := State{Position: At(45, -75), AltitudeFt: 5000, HeadingDeg: 350, GroundspeedKts: 140}
	accel := TurnAccelDegPerSec2Kts(140)
	assert.InDelta(t, 0.68, accel, 0.01, "a five-degree-a-second roll at 140 knots")
	next := Step(s, Targets{TrackDeg: 20, HasTrack: true}, a320, 1)
	assert.InDelta(t, accel, next.TurnRateDegPerSec, 1e-9, "rolling in, not at full rate")
	assert.InDelta(t, 350+accel, next.HeadingDeg, 1e-9, "right, through north")
	for range 4 {
		next = Step(next, Targets{TrackDeg: 20, HasTrack: true}, a320, 1)
	}
	assert.InDelta(t, AirTurnDegPerSec, next.TurnRateDegPerSec, 1e-9, "standard rate once rolled in")
	for i := 0; i < 120 && next.HeadingDeg != 20; i++ {
		prev := next
		next = Step(next, Targets{TrackDeg: 20, HasTrack: true}, a320, 0.25)
		assert.LessOrEqual(t, math.Abs(next.TurnRateDegPerSec-prev.TurnRateDegPerSec), 0.6, "rolls out gradually")
		assert.LessOrEqual(t, math.Abs(AngleDiff(next.HeadingDeg, 20)), math.Abs(AngleDiff(prev.HeadingDeg, 20))+1e-9, "never past the track")
	}
	assert.Equal(t, 20.0, next.HeadingDeg, "rolled out on the track")
	assert.Zero(t, next.TurnRateDegPerSec)

	left := Step(State{HeadingDeg: 10, AltitudeFt: 5000, GroundspeedKts: 140}, Targets{TrackDeg: 350, HasTrack: true}, a320, 1)
	assert.InDelta(t, -accel, left.TurnRateDegPerSec, 1e-9, "left")
	level := Step(State{HeadingDeg: 90, AltitudeFt: 5000, GroundspeedKts: 140, TurnRateDegPerSec: 3}, Targets{}, a320, 1)
	assert.InDelta(t, 3-accel, level.TurnRateDegPerSec, 1e-9, "no track: rolls out where it is")

	// On the ground the tiller is turned over a second (#1141): the nose's
	// rate builds to fifteen degrees a second rather than starting at it.
	taxi := State{HeadingDeg: 90, OnGround: true, GroundspeedKts: TaxiKts}
	next = Step(taxi, Targets{TrackDeg: 180, HasTrack: true}, a320, 0.25)
	assert.InDelta(t, GroundTurnAccelDegPerSec2*0.25, next.TurnRateDegPerSec, 1e-9, "the nosewheel's rate builds")
	for range 3 {
		next = Step(next, Targets{TrackDeg: 180, HasTrack: true}, a320, 0.25)
	}
	assert.InDelta(t, GroundTurnDegPerSec, next.TurnRateDegPerSec, 1e-9, "full rate after a second")
	next = Step(State{HeadingDeg: 90, OnGround: true}, Targets{TrackDeg: 180, HasTrack: true}, a320, 2)
	assert.InDelta(t, 90, next.HeadingDeg, 1e-9, "standing still, the nosewheel turns nothing")
	stopping := Step(State{HeadingDeg: 90, OnGround: true, TurnRateDegPerSec: 15}, Targets{TrackDeg: 180, HasTrack: true}, a320, 0.25)
	assert.InDelta(t, 90, stopping.HeadingDeg, 1e-9, "a turn the aircraft stopped in stops with it")
}

func TestAFastAircraftTurnsAtTheRateItsBankAllows(t *testing.T) {
	assert.Equal(t, AirTurnDegPerSec, AirTurnRateDegPerSec(140), "standard rate on an approach")
	assert.InDelta(t, 2.1, AirTurnRateDegPerSec(250), 0.1, "about two degrees a second at 250 knots")
	s := State{AltitudeFt: 5000, HeadingDeg: 0, GroundspeedKts: 250, TurnRateDegPerSec: AirTurnRateDegPerSec(250) + 0.1}
	assert.InDelta(t, AirTurnRateDegPerSec(250), Step(s, Targets{TrackDeg: 180, HasTrack: true}, a320, 1).TurnRateDegPerSec, 1e-9,
		"slowed to the rate its bank gives")
}

func TestStepChangesSpeedAtItsRates(t *testing.T) {
	air := State{AltitudeFt: 5000, GroundspeedKts: 200}
	assert.InDelta(t, 204, Step(air, Targets{SpeedKts: 250, HasSpeed: true}, a320, 2).GroundspeedKts, 1e-9)
	assert.InDelta(t, 197, Step(air, Targets{SpeedKts: 150, HasSpeed: true}, a320, 2).GroundspeedKts, 1e-9)
	assert.InDelta(t, 201, Step(air, Targets{SpeedKts: 201, HasSpeed: true}, a320, 2).GroundspeedKts, 1e-9)
	ground := State{OnGround: true, GroundspeedKts: 5}
	assert.InDelta(t, 0, Step(ground, Targets{SpeedKts: 0, HasSpeed: true}, a320, 2).GroundspeedKts, 1e-9, "braking, never below zero")
	assert.InDelta(t, 11, Step(ground, Targets{SpeedKts: 15, HasSpeed: true}, a320, 2).GroundspeedKts, 1e-9)
}

func TestStepClimbsAndDescendsAtRatesThatBuild(t *testing.T) {
	s := State{AltitudeFt: 5000, GroundspeedKts: 250}
	up := Step(s, Targets{AltitudeFt: 10000, HasAltitude: true}, a320, 2)
	assert.InDelta(t, 2*VerticalAccelFPMPerSec, up.VerticalSpeedFPM, 1e-9, "the climb builds")
	for range 20 {
		up = Step(up, Targets{AltitudeFt: 10000, HasAltitude: true}, a320, 1)
	}
	assert.InDelta(t, 2000, up.VerticalSpeedFPM, 1e-9, "to the climb rate")
	down := Step(State{AltitudeFt: 5000, VerticalSpeedFPM: -1800}, Targets{AltitudeFt: 3000, HasAltitude: true}, a320, 3)
	assert.InDelta(t, 4910, down.AltitudeFt, 1e-6, "descending at the descent rate")
	assert.InDelta(t, -1800, down.VerticalSpeedFPM, 1e-9)
	glide := Step(State{AltitudeFt: 2000, VerticalSpeedFPM: -700}, Targets{AltitudeFt: 0, HasAltitude: true, VerticalSpeedFPM: 700}, a320, 6)
	assert.InDelta(t, 1930, glide.AltitudeFt, 1e-6, "a glide path's rate, pointed down")
	assert.InDelta(t, -700, glide.VerticalSpeedFPM, 1e-9)
	onGround := Step(State{OnGround: true, AltitudeFt: 374}, Targets{AltitudeFt: 5000, HasAltitude: true}, a320, 3)
	assert.Equal(t, 374.0, onGround.AltitudeFt)
	assert.Zero(t, onGround.VerticalSpeedFPM)
	level := Step(State{AltitudeFt: 5000, VerticalSpeedFPM: 1000}, Targets{}, a320, 1)
	assert.InDelta(t, 1000-VerticalAccelFPMPerSec, level.VerticalSpeedFPM, 1e-9, "no level: it levels where it is")
}

// The live finding (#1126): within 50 feet of a level the altitude was set
// to it in one step, and the vertical speed to zero, so every level-off was
// a jump. A level is captured now: the climb eases off and arrives on it.
func TestALevelIsCapturedNotJumpedTo(t *testing.T) {
	for _, dt := range []float64{0.25, 1} {
		s := State{AltitudeFt: 5000, GroundspeedKts: 250, VerticalSpeedFPM: 2000}
		for i := 0; i < int(120/dt) && !(s.AltitudeFt == 6000 && s.VerticalSpeedFPM == 0); i++ {
			prev := s
			s = Step(s, Targets{AltitudeFt: 6000, HasAltitude: true}, a320, dt)
			assert.LessOrEqual(t, s.AltitudeFt, 6000.0, "never past the level (dt %v)", dt)
			assert.LessOrEqual(t, math.Abs(s.VerticalSpeedFPM-prev.VerticalSpeedFPM), 2*VerticalAccelFPMPerSec*dt+1e-9,
				"the vertical speed eases off (dt %v, at %.1f ft)", dt, s.AltitudeFt)
			assert.InDelta(t, prev.AltitudeFt+s.VerticalSpeedFPM*dt/60, s.AltitudeFt, 2*VerticalAccelFPMPerSec/60*dt*dt,
				"no jump in altitude beyond the last step's easing (dt %v)", dt)
		}
		assert.Equal(t, 6000.0, s.AltitudeFt, "level (dt %v)", dt)
		assert.Zero(t, s.VerticalSpeedFPM)
	}
	over := Step(State{AltitudeFt: 9999, VerticalSpeedFPM: 50}, Targets{AltitudeFt: 10000, HasAltitude: true}, a320, 30)
	assert.LessOrEqual(t, over.AltitudeFt, 10000.0, "never passes the target, even in a long step")
	assert.InDelta(t, 10000, over.AltitudeFt, 1)
}

func TestStepMovesAlongTheNewHeading(t *testing.T) {
	s := State{Position: At(45, -75), HeadingDeg: 0, GroundspeedKts: 360, AltitudeFt: 5000}
	next := Step(s, Targets{}, a320, 10)
	assert.InDelta(t, 1, DistanceNM(s.Position, next.Position), 1e-6, "360 knots for ten seconds is a mile")
	assert.InDelta(t, 0, BearingDeg(s.Position, next.Position), 0.01)
	assert.Equal(t, s, Step(s, Targets{TrackDeg: 90, HasTrack: true}, a320, 0))
}
