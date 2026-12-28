package motion

import "math"

// The rollout: from the wheels meeting the runway to the aircraft turning off
// it. A crew brakes for an exit rather than to a stop: it picks the first one
// it can make braking normally and arrives at the speed that exit is taken at,
// a high-speed exit at thirty knots and a right-angle one at a taxi's corner
// speed. This keeps the runway occupied for less time than slowing to taxi
// speed and then looking for a way off.
const (
	// RolloutDecelKtsPerSec and RolloutRapidExitKts are a rollout's braking
	// and high-speed exit speed where the performance names none: a
	// narrowbody's.
	RolloutDecelKtsPerSec = 3.0
	RolloutRapidExitKts   = 30.0
	// RapidExitDeg is the sharpest turn off the runway taken at the exit
	// speed: a high-speed exit leaves at about thirty degrees. Anything
	// sharper is taken at its taxi corner speed (CornerKts).
	RapidExitDeg = 45.0
	// RolloutExitKts is what a rollout with no exit planned slows to before
	// it looks for a way off.
	RolloutExitKts = 15.0
	// RolloutStopMarginM is how much runway a rollout keeps in hand at exit
	// speed, and RolloutMaxDecelKtsPerSec the hardest it brakes to keep it or
	// to make the exit it chose, about 3 m/s², maximum autobrake.
	RolloutStopMarginM       = 300.0
	RolloutMaxDecelKtsPerSec = 6.0
)

func (p *Performance) landingDecel() float64 {
	if p.LandingDecelKtsPerSec > 0 {
		return p.LandingDecelKtsPerSec
	}
	return RolloutDecelKtsPerSec
}

func (p *Performance) rapidExitKts() float64 {
	if p.ExitKts > 0 {
		return p.ExitKts
	}
	return RolloutRapidExitKts
}

// rollout is dt seconds of the rollout.
func (f *Flight) rollout(dt float64) {
	// Down the centreline, not along the course from where the wheels met the
	// pavement, which would keep whatever offset the final had left.
	far := Destination(f.now.Runway.Threshold, f.now.Runway.CourseDeg, 1)
	track := Centreline(f.now.Runway.Threshold, far, f.State.Position, RolloutPerNM, RolloutCutDeg)
	if !f.planned {
		f.planned = true
		f.planExit()
		f.rollPastTaken()
	}

	if f.exitPlan == nil {
		// No exit to slow for: down to taxi speed, then the first way off
		// ahead.
		f.State = Step(f.State, Targets{TrackDeg: track, HasTrack: true,
			SpeedKts: RolloutExitKts, HasSpeed: true, DecelKtsPerSec: f.stopDecel()}, f.Perf, dt)
		if f.State.GroundspeedKts <= RolloutExitKts {
			f.Phase = PhaseStopped
			// Off at the first exit ahead, and clear of the runway: the
			// landing is not over while the aircraft is on it.
			if f.exit != nil {
				if route := f.exit(f.State.Position, f.State.HeadingDeg); len(route) > 0 {
					f.turnOff(route)
				}
			}
		}
		return
	}

	if !f.weighed && f.toExitM()-f.exitLeadM <= exitWeighM {
		// Somebody can have stopped in it since the wheels met the runway.
		f.weighed = true
		f.rollPastTaken()
	}
	toGo := f.toExitM()
	speed, decel := f.exitProfile(toGo)
	f.State = Step(f.State, Targets{TrackDeg: track, HasTrack: true,
		SpeedKts: speed, HasSpeed: true, DecelKtsPerSec: decel}, f.Perf, dt)
	if f.toExitM() <= f.exitLeadM-exitSettleM+TurnMarginM+f.State.GroundspeedKts*mpsPerKt*dt {
		// At the turn off: the taxi takes it from here, at the speed it has.
		route := f.exitPlan
		f.exitPlan = nil
		f.Phase = PhaseStopped
		f.turnOff(route)
	}
}

// turnOff taxis off the runway along an exit route, from where the aircraft is
// to the exit's first point and round the corner there. Unlike a taxi route
// given again, it is never joined part-way along: an exit angled back toward
// the aircraft runs its first leg alongside the runway, and joining it there
// would skip the corner and cut across wide of the taxiway.
//
// A high-speed exit is rolled along at the speed it was taken at, and the aircraft
// slows to taxi before the first corner or the end, clear of the runway. Slowing at
// the start of the exit kept arrivals at O'Hare (kord/23, 28 December 2026) on the
// runway for 74 seconds, half of them on the exit. Eleven of the eighteen sent around
// behind them would have found it clear.
func (f *Flight) turnOff(route []Point) {
	f.Taxi(route, nil)
	if kts := math.Min(f.exitKts, f.State.GroundspeedKts); kts > TaxiKts {
		f.taxi.now.ExitKts = kts
	}
	f.taxi.now.From, f.taxi.now.Started = f.State.Position, true
}

// exitWatchM is how far along a high-speed exit the way has to be clear to roll
// along it faster than a taxi: enough to stop FollowM behind another aircraft.
const exitWatchM = 2 * FollowM

// slowBehind ends the speed of the exit where another aircraft is on the way ahead.
func (f *Flight) slowBehind() {
	if f.taxi.now.ExitKts == 0 {
		return
	}
	path := f.taxi.ahead(f.State.Position, exitWatchM)
	for _, neighbour := range f.traffic {
		for i := 1; i < len(path) && neighbour.State.OnGround; i++ {
			if offLegM(path[i-1], path[i], neighbour.State.Position) <= followLaneM {
				f.taxi.now.ExitKts = 0
				return
			}
		}
	}
}

// toExitM is how far along the runway the planned exit leaves it.
func (f *Flight) toExitM() float64 {
	nose := Destination(f.State.Position, f.now.Runway.CourseDeg, 1)
	return AlongTrackNM(f.State.Position, nose, f.exitPlan[0]) * MetresPerNM
}

// planExit chooses the exit the rollout slows for: the first ahead that
// braking no harder than RolloutFirmBraking times the performance's rate
// arrives at at that exit's speed, as a crew sets the autobrake for the exit
// it means to make. None where the airport draws no such exit ahead.
func (f *Flight) planExit() {
	f.exitPlan = nil
	if f.exit != nil {
		f.exitFrom(f.State.Position, func([]Point) bool { return true })
	}
}

// exitFrom plans the first exit ahead of from that the aircraft can make and that
// suits. The plan stands as it was where none does.
func (f *Flight) exitFrom(from Point, suits func(route []Point) bool) {
	firm := f.Perf.landingDecel() * RolloutFirmBraking
	was, wasKts, wasLeadM := f.exitPlan, f.exitKts, f.exitLeadM
	for range rolloutExitsWeighed {
		route := f.exit(from, f.now.Runway.CourseDeg)
		if len(route) < 2 {
			break
		}
		turn := AngleDiff(f.now.Runway.CourseDeg, BearingDeg(route[0], route[1]))
		kts := f.Perf.rapidExitKts()
		if math.Abs(turn) > RapidExitDeg {
			kts = math.Min(kts, CornerKts(turn))
		}
		f.exitPlan, f.exitKts, f.exitLeadM = route, kts, TurnLeadM(turn, kts)+exitSettleM
		s := f.toExitM() - f.exitLeadM
		v, u := f.State.GroundspeedKts*mpsPerKt, kts*mpsPerKt
		if s > 0 && (v <= u || (v*v-u*u)/(2*s)/mpsPerKt <= firm) && suits(route) {
			return
		}
		// Past this one: the next exit beyond it.
		from = Destination(route[0], f.now.Runway.CourseDeg, 1/MetresPerNM)
	}
	f.exitPlan, f.exitKts, f.exitLeadM = was, wasKts, wasLeadM
}

// RolloutFirmBraking is how much harder than its usual rate a crew brakes to
// make an exit rather than roll on to the next.
const RolloutFirmBraking = 1.25

// rolloutExitsWeighed bounds how many exits a rollout considers in turn.
const rolloutExitsWeighed = 12

// exitSettleM is how far before the turn off the rollout is at the exit's
// speed, so the taxi takes over at it rather than braking into the corner.
const exitSettleM = 20.0

// exitProfile is the speed to hold and how hard to brake toGoM from the
// planned exit: never faster than braking at the performance's rate still
// arrives at it at its speed, and harder where that is already too late.
func (f *Flight) exitProfile(toGoM float64) (speed, decel float64) {
	u := f.exitKts * mpsPerKt
	a := f.Perf.landingDecel() * mpsPerKt
	s := math.Max(0, toGoM-f.exitLeadM)
	limit := math.Sqrt(u*u+2*a*s) / mpsPerKt
	gs := f.State.GroundspeedKts
	speed = math.Max(f.exitKts, math.Min(gs, limit))
	decel = f.Perf.landingDecel()
	if gs > limit && s > 0 {
		v := gs * mpsPerKt
		decel = math.Min(RolloutMaxDecelKtsPerSec, math.Max(decel, (v*v-u*u)/(2*s)/mpsPerKt))
	}
	return speed, decel
}

// stopDecel is how hard a rollout with no exit planned brakes: the
// performance's rate, but never less than what reaches RolloutExitKts
// RolloutStopMarginM before the runway's far end, up to
// RolloutMaxDecelKtsPerSec. A short runway is braked on harder rather than
// run off.
func (f *Flight) stopDecel() float64 {
	gs := f.State.GroundspeedKts
	decel := f.Perf.landingDecel()
	if f.now.Runway.LengthM <= 0 || gs <= RolloutExitKts {
		return decel
	}
	far := Destination(f.now.Runway.Threshold, f.now.Runway.CourseDeg, 1)
	along := AlongTrackNM(f.now.Runway.Threshold, far, f.State.Position) * MetresPerNM
	left := f.now.Runway.LengthM - along - RolloutStopMarginM
	v, exit := gs*mpsPerKt, RolloutExitKts*mpsPerKt
	needed := RolloutMaxDecelKtsPerSec
	if left > 0 {
		needed = (v*v - exit*exit) / (2 * left) / mpsPerKt
	}
	return min(RolloutMaxDecelKtsPerSec, max(decel, needed))
}
