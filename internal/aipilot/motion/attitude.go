package motion

import "math"

// How an aircraft looks while it flies: its attitude and configuration
// (#1127). Motion decides nothing about where the aircraft goes from these;
// they are what a cockpit draws, computed here because only the flight knows
// the phase it is in. A cockpit sees an aircraft roll into the turn it is
// flying, rotate, flare and put its gear down on the final, instead of
// yawing round wings level and landing nose level and clean.
//
// Every one of them moves at a rate, as its turn rate and vertical speed do
// (#1126), so no sample carries a step.

// Rates and settings of the dressing, named so a test and a reader agree.
const (
	// PitchRateDegPerSec is how fast the nose moves: a rotation to the climb
	// attitude takes about three seconds.
	PitchRateDegPerSec = 3.0
	// CleanAlphaDeg and FlapsAlphaDeg are the angle of attack clean and the
	// extra a full flap setting flies at: about 3 and 6 degrees, so a 3°
	// glide path is flown about 3° nose up.
	CleanAlphaDeg = 3.0
	FlapsAlphaDeg = 3.0
	// GearPerSec is how fast the gear travels: eight seconds up or down.
	GearPerSec = 1.0 / 8
	// GearUpFt is the height above the runway the gear comes up after
	// take-off, climbing; GearDownFt the height on the final it goes down.
	GearUpFt   = 400.0
	GearDownFt = 2500.0
	// FlapsPerSec is how fast the flaps travel: ten seconds end to end.
	FlapsPerSec = 0.1
	// TakeoffFlaps is the setting taxied out and taken off with.
	TakeoffFlaps = 0.25
	// ThrustReductionFt is the height above the runway climbing away at
	// which take-off thrust comes back to climb thrust.
	ThrustReductionFt = 1500.0
	// ThrustPerSec is how fast the engines spool.
	ThrustPerSec = 0.5
	// SpeedbrakePerSec is how fast the spoilers move: they deploy on the
	// rollout in a second.
	SpeedbrakePerSec = 1.0
)

// dress moves the aircraft's attitude and configuration dt seconds toward
// what its phase and motion call for.
func (f *Flight) dress(dt float64) {
	target := f.dressing()
	s := &f.State
	// The bank follows the turn rate, which already rolls at
	// RollRateDegPerSec; the margin only eases out the last step of a
	// roll-out, where the turn stops on the track.
	s.RollDeg = toward(s.RollDeg, target.RollDeg, 2*RollRateDegPerSec*dt)
	s.PitchDeg = toward(s.PitchDeg, target.PitchDeg, PitchRateDegPerSec*dt)
	s.Gear = toward(s.Gear, target.Gear, GearPerSec*dt)
	s.Flaps = toward(s.Flaps, target.Flaps, FlapsPerSec*dt)
	s.Thrust = toward(s.Thrust, target.Thrust, ThrustPerSec*dt)
	s.Speedbrake = toward(s.Speedbrake, target.Speedbrake, SpeedbrakePerSec*dt)
	f.light()
}

// settle puts the aircraft in its attitude and configuration at once: a
// flight that starts, or a flight restored from a snapshot that predates
// them, is drawn as it would be rather than lowering its gear on the stand.
func (f *Flight) settle() {
	target := f.dressing()
	s := &f.State
	s.RollDeg, s.PitchDeg, s.Gear, s.Flaps, s.Thrust, s.Speedbrake =
		target.RollDeg, target.PitchDeg, target.Gear, target.Flaps, target.Thrust, target.Speedbrake
	f.light()
	f.now.Dressed = true
}

// dressing is the attitude and configuration the aircraft is moving toward.
// Roll follows the turn rate, which already rolls in and out (#1126).
func (f *Flight) dressing() State {
	s := f.State
	var t State
	height := s.AltitudeFt - f.now.Runway.ElevationFt
	if f.now.Runway.Ident == "" {
		height = math.Inf(1)
	}

	// Roll: the bank that flies this turn rate at this speed,
	// tan(bank) = V ω / g.
	if !s.OnGround {
		v := s.GroundspeedKts * mpsPerKt
		t.RollDeg = deg(math.Atan(v * rad(s.TurnRateDegPerSec) / gravityMPS2))
	}

	// Flaps: by speed in the air, as a crew sets them, from full at the
	// approach speed to clean seventy knots above it; on the ground, the
	// take-off setting taxiing out, full on the rollout, up taxiing in.
	switch {
	case !s.OnGround:
		over := s.GroundspeedKts - f.Perf.ApproachKts
		switch {
		case over <= 10:
			t.Flaps = 1
		case over <= 40:
			t.Flaps = 0.5
		case over <= 70:
			t.Flaps = TakeoffFlaps
		}
	case f.Phase == PhaseRollout:
		t.Flaps = s.Flaps
	case f.now.Landed || f.Phase == PhaseParked || f.Phase == PhasePushback:
		t.Flaps = 0
	default:
		t.Flaps = TakeoffFlaps
	}

	// Gear: down on the ground; up once climbing away above GearUpFt, down
	// again on the final below GearDownFt; otherwise where it is.
	switch {
	case s.OnGround:
		t.Gear = 1
	case f.Phase == PhaseFinal && height < GearDownFt:
		t.Gear = 1
	case height > GearUpFt && (s.VerticalSpeedFPM > 0 || f.Phase == PhaseAirborne):
		t.Gear = 0
	default:
		t.Gear = s.Gear
	}

	// Pitch: the flight path angle and the angle of attack the flaps fly at,
	// in the air; level on the ground, the nose coming down on the rollout.
	if !s.OnGround {
		gs := math.Max(s.GroundspeedKts, 60) * FeetPerNM / 3600
		path := deg(math.Atan2(s.VerticalSpeedFPM/60, gs))
		t.PitchDeg = path + CleanAlphaDeg + FlapsAlphaDeg*s.Flaps
	}

	// Thrust and spoilers by what the aircraft is doing.
	switch {
	case f.Phase == PhaseTakeoff, f.Phase == PhaseAirborne && height < ThrustReductionFt && s.VerticalSpeedFPM >= 0:
		t.Thrust = 1
	case f.Phase == PhaseRollout:
		t.Thrust, t.Speedbrake = 0, 1
	case s.OnGround:
		t.Thrust = 0
		if s.GroundspeedKts > 0 || f.Phase == PhaseTaxiing {
			t.Thrust = 0.15
		}
	case f.Phase == PhaseFinal:
		t.Thrust = 0.45
		if height < 30 {
			t.Thrust = 0 // retard in the flare
		}
	case s.VerticalSpeedFPM > 500:
		t.Thrust = 0.85
	case s.VerticalSpeedFPM < -500:
		t.Thrust = 0.2
	default:
		t.Thrust = 0.6
	}
	return t
}
