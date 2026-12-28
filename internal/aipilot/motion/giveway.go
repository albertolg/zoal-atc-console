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
	// giveWayClearM is how far another aircraft has to stand from the way on for
	// this one to pass it, and giveWayPastM how much of the way on is looked at:
	// to beyond anything standing at the join.
	giveWayClearM = GiveWayStopM - 5
	giveWayPastM  = 4 * GiveWayStopM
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
	_, busy := f.atJoin(join)
	return busy
}

// atJoin is the aircraft joinBusy waits for.
func (f *Flight) atJoin(join Point) (Neighbour, bool) {
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround || f.drivesOutOf(neighbour) {
			continue
		}
		away := DistanceNM(other.Position, join) * MetresPerNM
		// Ground named one stationary aircraft holding short on the other leg.
		// Traffic on the junction itself or on our route still stops the taxi.
		if neighbour.FlightID != "" && neighbour.FlightID == f.taxi.now.Passing &&
			other.GroundspeedKts == 0 && away >= giveWayClearM {
			continue
		}
		if f.goesBefore(neighbour) {
			continue
		}
		if away <= giveWayAtM {
			return neighbour, true
		}
		if away > giveWayComingM || other.GroundspeedKts < giveWayMovingKts {
			continue
		}
		if abs(AngleDiff(other.HeadingDeg, BearingDeg(other.Position, join))) <= giveWayTowardDeg {
			return neighbour, true
		}
	}
	return Neighbour{}, false
}

// standsGivingWay is the way on of an aircraft standing short of its join with
// nothing else keeping it there, and nil for any other. One Ground has sent on
// past a named aircraft is Ground's to order.
func (f *Flight) standsGivingWay() []Point {
	t := f.taxi
	if f.Phase != PhaseTaxiing || t == nil || t.now.GiveWay == nil || t.now.GaveWay || t.now.Passing != "" ||
		f.now.Paused || f.Holding() || f.State.GroundspeedKts >= standingKts || t.now.Next > t.index(*t.now.GiveWay) ||
		DistanceNM(f.State.Position, *t.now.GiveWay)*MetresPerNM > GiveWayStopM+TurnMarginM {
		return nil
	}
	return t.ahead(f.State.Position, giveWayPastM)
}

// goesBefore is whether this aircraft goes and the other waits, where each
// stands giving way at the same join and so waits for the other. AAL2419 and
// AAL947 stood 88 minutes that way at O'Hare.
//
// Both work it out from the same facts and get opposite answers, so never both
// go: the First does, unless the other stands in its way and it does not stand
// in the other's. Where each stands in the other's way, both stay. A real pilot
// is never passed, since nobody here knows what they will do.
func (f *Flight) goesBefore(n Neighbour) bool {
	if n.Piloted || n.GivingWay == nil {
		return false
	}
	mine := f.standsGivingWay()
	if mine == nil || *f.taxi.now.GiveWay != n.GivingWayAt || !passesClear(mine, n.State.Position) {
		return false
	}
	return !n.First || !passesClear(n.GivingWay, f.State.Position)
}

// passesClear is whether path keeps giveWayClearM from p all along.
func passesClear(path []Point, p Point) bool {
	for i := 1; i < len(path); i++ {
		if p.MetersFromSegment(path[i-1], path[i]) < giveWayClearM {
			return false
		}
	}
	return true
}

// index is the route point nearest p.
func (t *Taxi) index(p Point) int {
	return t.nearestPoint(p)
}
