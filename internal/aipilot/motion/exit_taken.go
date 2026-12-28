package motion

// An exit with another aircraft standing in it. Turning off behind that one leaves
// the tail near the runway and the exit shut to everybody after, so a crew rolls on
// to the next. AAL1088 turned off 08L at Miami on 27 December to within 14 metres of
// AAL2519, and DAL2836 behind it then stood on the runway for 55 minutes.
//
// It rolls on only to an exit it can make, not much further on, with nobody near it.
// Otherwise it turns off where it would have.
const (
	// RolloutWatchM is how far round an aircraft rolling out sees the others: the
	// longest runway's exits.
	RolloutWatchM = 5000.0
	// exitTakenM is how near the way off another aircraft stands and is in it: two
	// airliners' half spans and a little.
	exitTakenM = 40.0
	// exitFreeM is how far from the next way off every other aircraft has to be,
	// moving ones too: nobody is about to stop in it.
	exitFreeM = FollowM
	// exitRollOnM is the furthest it rolls on for one, about a minute at an exit's
	// speed.
	exitRollOnM = 1000.0
	// exitWeighM is how far from the turn off the exit is looked at again.
	exitWeighM = 200.0
)

// rollPastTaken plans the next exit where the one planned is taken.
func (f *Flight) rollPastTaken() {
	if f.exitPlan == nil || !f.anyNear(f.exitPlan, exitTakenM, true) {
		return
	}
	taken := f.exitPlan[0]
	f.exitFrom(Destination(taken, f.now.Runway.CourseDeg, 1/MetresPerNM), func(route []Point) bool {
		return DistanceNM(taken, route[0])*MetresPerNM <= exitRollOnM && !f.anyNear(route, exitFreeM, false)
	})
}

// anyNear is whether another aircraft on the ground is within metres of a way off,
// counting only the ones that stand where standing is set.
func (f *Flight) anyNear(route []Point, metres float64, standing bool) bool {
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround || standing && other.GroundspeedKts >= standingKts {
			continue
		}
		for i := 1; i < len(route); i++ {
			if offLegM(route[i-1], route[i], other.Position) <= metres {
				return true
			}
		}
	}
	return false
}

// offLegM is how far p is from the nearest point of the leg from a to b.
func offLegM(a, b, p Point) float64 {
	along := AlongTrackNM(a, b, p)
	switch {
	case along <= 0:
		return DistanceNM(a, p) * MetresPerNM
	case along >= DistanceNM(a, b):
		return DistanceNM(b, p) * MetresPerNM
	}
	return abs(CrossTrackNM(a, b, p)) * MetresPerNM
}

// WatchM is how far round the aircraft needs to see the others on the ground.
func (f *Flight) WatchM() float64 {
	if f.Phase == PhaseRollout {
		return RolloutWatchM
	}
	return 2 * FollowM
}
