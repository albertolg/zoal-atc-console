package motion

import "math"

// Rates the dynamics use, as named constants so a test and a reader agree.
const (
	// AirTurnDegPerSec is a standard-rate turn: the fastest an aircraft in
	// the air turns, and the rate it turns at where MaxBankDeg allows it.
	AirTurnDegPerSec = 3.0
	// MaxBankDeg is the steepest an airliner banks in a turn. Above about
	// 170 knots a standard-rate turn needs more than that, so the rate is
	// the one this bank gives: at 250 knots, about two degrees a second.
	MaxBankDeg = 25.0
	// TurnAccelDegPerSec2 is how fast the turn rate changes: rolling into a
	// standard-rate turn takes two and a half seconds, and rolling out the
	// same, rather than the heading starting and stopping at full rate.
	TurnAccelDegPerSec2 = 1.2
	// RollRateDegPerSec is how fast an aircraft rolls into and out of a
	// bank. The turn rate follows the bank, so at speed it changes more
	// slowly than TurnAccelDegPerSec2: at 250 knots a roll into a 25° bank
	// takes five seconds rather than two, and the wings are not seen to
	// snap over (#1127).
	RollRateDegPerSec = 5.0
	// GroundTurnDegPerSec is the fastest a taxiing aircraft's nose comes
	// round, and MinTurnRadiusM the tightest circle its nosewheel steers:
	// slower than MinTurnRadiusM*GroundTurnDegPerSec allows, the radius
	// limits the rate, so an aircraft barely moving barely turns.
	GroundTurnDegPerSec = 15.0
	MinTurnRadiusM      = 10.0
	// GroundTurnAccelDegPerSec2 is how fast the nose's turn rate changes as
	// the tiller is turned: to the full fifteen degrees a second over a
	// second. Turned at once, a cockpit sent samples at intervals could not
	// know where between two of them a turn began, and drew the nose up to a
	// quarter of the angle turned in one interval off at every corner (#1141).
	GroundTurnAccelDegPerSec2 = 15.0
	// AirAccelKtsPerSec and AirDecelKtsPerSec are speed changes in the air.
	AirAccelKtsPerSec = 2.0
	AirDecelKtsPerSec = 1.5
	// GroundAccelKtsPerSec and GroundDecelKtsPerSec are speed changes on the
	// ground: throttle up, and braking.
	GroundAccelKtsPerSec = 3.0
	GroundDecelKtsPerSec = 4.0
	// VerticalAccelFPMPerSec is how fast the vertical speed changes, about
	// an eighth of a g: a climb of 2,000 fpm builds over eight seconds after
	// lift-off, and levels off over the last 130 feet.
	VerticalAccelFPMPerSec = 250.0
	// LevelOffFt is how near a level counts as reaching it, for a leg that
	// ends there. Step itself captures a level continuously and arrives on it.
	LevelOffFt = 50.0
)

// Step is where an aircraft is dt seconds later, holding targets. Every rate
// it changes, it changes continuously: the samples a cockpit draws are the
// samples it computes, and a step in one is a jerk on the screen that no
// smoothing there can take out (#1126).
//
//   - Lateral, in the air: the turn rate (TurnRateDegPerSec) moves toward the
//     rate wanted by at most TurnAccelDegPerSec2Kts(groundspeed)*dt. With HasTrack the rate
//     wanted points the short way (AngleDiff) to TrackDeg, at most
//     AirTurnRateDegPerSec(groundspeed), and slows as the track comes up so
//     the roll-out ends on it (the rate from which TurnAccelDegPerSec2 stops
//     in the turn remaining). A step that would pass TrackDeg ends on it, with
//     the rate 0. Without HasTrack the aircraft rolls out where it is.
//   - Lateral, on the ground: the same, with the tiller's
//     GroundTurnAccelDegPerSec2 and never faster than
//     GroundTurnRateDegPerSec(groundspeed), which a nosewheel barely moving
//     barely turns at.
//   - Speed: with HasSpeed, the groundspeed moves toward SpeedKts by at most
//     accel*dt or decel*dt (the air or ground constants above, or
//     DecelKtsPerSec where it is set), landing
//     exactly on it when closer than that, never below zero.
//   - Vertical: on the ground, VerticalSpeedFPM is 0 and the altitude holds.
//     In the air with HasAltitude, the vertical speed wanted points toward
//     AltitudeFt, at VerticalSpeedFPM where that is non-zero (a glide path)
//     or else perf.ClimbFPM up or perf.DescentFPM down, and no faster than
//     the rate from which VerticalAccelFPMPerSec slows to ArriveFPM by the
//     target: a level-off is captured, and a flare is the same capture with
//     the touchdown rate to arrive at. The vertical speed moves toward the
//     rate wanted by at most VerticalAccelFPMPerSec*dt, and a step that
//     would pass the target ends on it with the vertical speed 0. In the air
//     without HasAltitude the aircraft levels where it is.
//   - Position: moves GroundspeedKts*dt/3600 nautical miles along the new
//     heading (Destination). Speed and heading are updated first.
//   - OnGround is carried unchanged: lifting off and touching down are the
//     caller's, which knows the runway.
//
// dt <= 0 returns s unchanged.
func Step(s State, t Targets, perf Performance, dt float64) State {
	if dt <= 0 {
		return s
	}

	next := s

	// Heading.
	if s.OnGround {
		next.HeadingDeg, next.TurnRateDegPerSec = turn(s, t, dt,
			GroundTurnRateDegPerSec(s.GroundspeedKts), GroundTurnAccelDegPerSec2)
	} else {
		next.HeadingDeg, next.TurnRateDegPerSec = turn(s, t, dt,
			AirTurnRateDegPerSec(s.GroundspeedKts), TurnAccelDegPerSec2Kts(s.GroundspeedKts))
	}

	// Speed.
	if t.HasSpeed {
		var accelRate, decelRate float64
		if s.OnGround {
			accelRate = GroundAccelKtsPerSec
			decelRate = GroundDecelKtsPerSec
		} else {
			accelRate = AirAccelKtsPerSec
			decelRate = AirDecelKtsPerSec
		}
		if t.DecelKtsPerSec > 0 {
			decelRate = t.DecelKtsPerSec
		}
		if t.SpeedKts > s.GroundspeedKts {
			next.GroundspeedKts = math.Min(t.SpeedKts, s.GroundspeedKts+accelRate*dt)
		} else {
			next.GroundspeedKts = math.Max(t.SpeedKts, s.GroundspeedKts-decelRate*dt)
		}
		if next.GroundspeedKts < 0 {
			next.GroundspeedKts = 0
		}
	}

	// Vertical.
	if s.OnGround {
		next.VerticalSpeedFPM = 0
	} else {
		next.AltitudeFt, next.VerticalSpeedFPM = climb(s, t, perf, dt)
	}

	// Position.
	if next.GroundspeedKts > 0 {
		distNM := next.GroundspeedKts * dt / 3600
		next.Position = Destination(next.Position, next.HeadingDeg, distNM)
	}

	return next
}

// turn is the heading and turn rate dt seconds on: the rate moves toward
// the one wanted by at most accel*dt and is never more than maxRate, which is
// what the speed allows, so an aircraft standing still turns nothing.
func turn(s State, t Targets, dt, maxRate, accel float64) (heading, rate float64) {
	want := 0.0
	remaining := 0.0
	if t.HasTrack {
		remaining = AngleDiff(s.HeadingDeg, t.TrackDeg)
		// The rate from which accel rolls out on the track (less the half
		// step sampling loses, as for a level-off in climb).
		half := accel * dt / 2
		limit := math.Min(maxRate, math.Sqrt(half*half+2*accel*math.Abs(remaining))-half)
		want = math.Copysign(limit, remaining)
	}
	rate = clamp(toward(s.TurnRateDegPerSec, want, accel*dt), -maxRate, maxRate)
	heading = Wrap360(s.HeadingDeg + rate*dt)
	if t.HasTrack {
		// Rolled out on the track: there with no rate, or a step that turned
		// at least the turn remaining in its direction at no more than the
		// rate a roll-out arrives with. (A sign change alone is not passing
		// it: turning away through the reciprocal flips it.) A track that
		// moved toward the nose faster than that, as a taxi's cut back onto
		// its centreline does, is turned through and captured coming back,
		// rather than the rate stopping in one step (#1141).
		passed := remaining != 0 && rate*remaining > 0 && math.Abs(rate*dt) >= math.Abs(remaining)
		gentle := math.Abs(rate) <= 2*accel*dt
		if passed && gentle || remaining == 0 && rate == 0 {
			return t.TrackDeg, 0
		}
	}
	return heading, rate
}

// climb is the altitude and vertical speed dt seconds on, in the air.
func climb(s State, t Targets, perf Performance, dt float64) (altitude, vs float64) {
	accel := VerticalAccelFPMPerSec
	want := 0.0
	remaining := 0.0
	if t.HasAltitude {
		remaining = t.AltitudeFt - s.AltitudeFt
		rate := t.VerticalSpeedFPM
		if rate == 0 {
			rate = perf.ClimbFPM
			if remaining < 0 {
				rate = perf.DescentFPM
			}
		}
		// The rate from which accel slows to ArriveFPM over what remains, in
		// feet per second: v^2 = arrive^2 + 2 a d, with d what remains after
		// this step at the present rate, so a sampled capture starts in time
		// and arrives at the level without passing it, or at the runway at
		// the touchdown rate.
		curve := accel
		if t.ArriveAccelFPMPerSec > 0 {
			curve = t.ArriveAccelFPMPerSec
		}
		arrive, a := math.Abs(t.ArriveFPM)/60, curve/60
		d := math.Max(0, math.Abs(remaining)-math.Abs(s.VerticalSpeedFPM)/60*dt)
		capture := 60 * math.Sqrt(arrive*arrive+2*a*d)
		want = math.Copysign(math.Min(math.Abs(rate), capture), remaining)
		if remaining == 0 {
			want = 0
		}
	}
	vs = toward(s.VerticalSpeedFPM, want, accel*dt)
	altitude = s.AltitudeFt + vs*dt/60
	if t.HasAltitude {
		// Arrived: a step that reached the target at no more than the rate a
		// capture arrives with. One faster than that (a level assigned a few
		// feet away mid-climb) goes through and is captured coming back,
		// rather than its vertical speed stopping in one step.
		reached := remaining == 0 || (t.AltitudeFt-altitude)*remaining <= 0
		gentle := math.Abs(vs) <= math.Max(2*accel*dt, math.Abs(t.ArriveFPM)+accel*dt)
		if reached && gentle {
			return t.AltitudeFt, 0
		}
	}
	return altitude, vs
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// toward is x moved toward target by at most step, landing on it when closer.
func toward(x, target, step float64) float64 {
	switch {
	case target > x+step:
		return x + step
	case target < x-step:
		return x - step
	default:
		return target
	}
}

// AirTurnRateDegPerSec is the fastest an aircraft at kts turns in the air:
// standard rate, or what MaxBankDeg gives at that speed where that is less
// (rate = g tan(bank) / V).
func AirTurnRateDegPerSec(kts float64) float64 {
	v := math.Max(kts, 1) * mpsPerKt
	return math.Min(AirTurnDegPerSec, deg(gravityMPS2*math.Tan(rad(MaxBankDeg))/v))
}

// TurnAccelDegPerSec2Kts is how fast the turn rate of an aircraft at kts
// changes: TurnAccelDegPerSec2, or what RollRateDegPerSec gives at that
// speed where that is less (dω = g/V dφ, near wings level).
func TurnAccelDegPerSec2Kts(kts float64) float64 {
	v := math.Max(kts, 1) * mpsPerKt
	return math.Min(TurnAccelDegPerSec2, gravityMPS2/v*RollRateDegPerSec)
}

// gravityMPS2 is the acceleration of gravity.
const gravityMPS2 = 9.80665

// mpsPerKt is a knot in metres per second.
const mpsPerKt = MetresPerNM / 3600

// GroundTurnRateDegPerSec is how fast a taxiing aircraft at kts turns: the
// rate a MinTurnRadiusM circle takes at that speed, never more than
// GroundTurnDegPerSec.
func GroundTurnRateDegPerSec(kts float64) float64 {
	return math.Min(GroundTurnDegPerSec, deg(math.Max(kts, 0)*mpsPerKt/MinTurnRadiusM))
}

// GroundTurnRadiusM is the circle a taxiing aircraft at kts turns on.
func GroundTurnRadiusM(kts float64) float64 {
	return math.Max(MinTurnRadiusM, math.Max(kts, 0)*mpsPerKt/rad(GroundTurnDegPerSec))
}
