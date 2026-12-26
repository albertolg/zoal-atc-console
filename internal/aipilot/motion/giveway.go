package motion

// Giving way at a join: Ground's "give way to the E75L". Ground decides the
// order, since it reserved the other aircraft's route first; the aircraft
// carries it out by stopping short of the join while traffic is at it or coming
// to it, and going once it is clear. Following (closingOn) does not cover this:
// it sees only an aircraft ahead in the lane and facing the same way, not one
// crossing in front.
const (
	// GiveWayStopM is how far short of the join the aircraft waits, centre
	// to join: clear of a wing passing over it.
	GiveWayStopM = 50.0
	// giveWayAtM is how near the join another aircraft is still at it, and
	// giveWayComingM how far out one moving toward it is still coming.
	giveWayAtM     = 60.0
	giveWayComingM = 300.0
	// giveWayTowardDeg is how nearly another aircraft has to be heading at
	// the join to be coming to it.
	giveWayTowardDeg = 45.0
	// giveWayMovingKts is how fast another aircraft has to be going to be
	// coming anywhere.
	giveWayMovingKts = 2.0
)

// GiveWay has the taxi give way at a point on its route.
func (f *Flight) GiveWay(at Point) {
	if f.taxi != nil {
		f.taxi.now.GiveWay, f.taxi.now.GaveWay = &at, false
	}
}

// givingWay is whether the aircraft is waiting short of its join for traffic.
// Once it goes on it does not stop there again: the join is then its own to
// clear.
func (f *Flight) givingWay() bool {
	t := f.taxi
	if t == nil || t.now.GiveWay == nil || t.now.GaveWay {
		return false
	}
	join := *t.now.GiveWay
	toGo := DistanceNM(f.State.Position, join) * MetresPerNM
	if t.now.Next > t.index(join) {
		t.now.GaveWay = true
		return false
	}
	v := f.State.GroundspeedKts * mpsPerKt
	braking := v * v / (2 * GroundDecelKtsPerSec * mpsPerKt)
	if toGo > GiveWayStopM+braking+TurnMarginM {
		return false
	}
	if f.joinBusy(join) {
		return true
	}
	if toGo <= GiveWayStopM+TurnMarginM {
		// At the stop with the join clear: on, and no stopping in it.
		t.now.GaveWay = true
	}
	return false
}

// joinBusy is whether another aircraft on the ground is at the join or
// moving toward it.
func (f *Flight) joinBusy(join Point) bool {
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround || f.drivesOutOf(neighbour) {
			continue
		}
		away := DistanceNM(other.Position, join) * MetresPerNM
		// Ground named one stationary aircraft holding short on the other leg.
		// Traffic on the junction itself or on our route still stops the taxi.
		if neighbour.FlightID != "" && neighbour.FlightID == f.taxi.now.Passing &&
			other.GroundspeedKts == 0 && away >= GiveWayStopM-5 {
			continue
		}
		if away <= giveWayAtM {
			return true
		}
		if away > giveWayComingM || other.GroundspeedKts < giveWayMovingKts {
			continue
		}
		if abs(AngleDiff(other.HeadingDeg, BearingDeg(other.Position, join))) <= giveWayTowardDeg {
			return true
		}
	}
	return false
}

// index is the route point nearest p.
func (t *Taxi) index(p Point) int {
	return t.nearestPoint(p)
}
