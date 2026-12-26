package motion

// Leaving a pile-up: two aircraft on the ground closer than their hulls allow.
// Nothing here puts them there, since a taxi stops FollowM behind the aircraft
// ahead, but a fault can, and the distance a taxi keeps then holds them
// together. The one behind waits for the one in front, which may be waiting for
// a clearance that the one behind is to get first. At O'Hare UAL2771 stood an
// hour that way, 1.6 metres behind SKW5402.
//
// So an aircraft that has been in one for pileUpWaitS stops waiting for the
// others in it that stand still, and leaves when its own clearance lets it. It
// still stops at every hold short, for every aircraft outside the pile-up, for
// one in it that moves, and for a real pilot wherever they are.
const (
	// pileUpM is how close, centre to centre, two aircraft are in a pile-up.
	// Well inside the 50 metres and more a taxi leaves when it stops behind
	// another, and shorter than an airliner.
	pileUpM = 20.0
	// pileUpWaitS is how long the aircraft waits before it leaves, so two that
	// pass close by and are gone again never count.
	pileUpWaitS = 60.0
	// standingKts is the speed under which another aircraft stands still.
	standingKts = 1.0
)

// piledWith is whether another aircraft is in a pile-up with this one.
func (f *Flight) piledWith(n Neighbour) bool {
	return !n.Piloted && n.State.OnGround &&
		DistanceNM(f.State.Position, n.State.Position)*MetresPerNM < pileUpM
}

// countPileUp counts the time spent in a pile-up, from nothing again once out
// of it.
func (f *Flight) countPileUp(dt float64) {
	for _, neighbour := range f.traffic {
		if f.piledWith(neighbour) {
			f.now.PiledS += dt
			return
		}
	}
	f.now.PiledS = 0
}

// drivingOut is whether the aircraft is leaving a pile-up: it has waited long
// enough, and nothing it was told keeps it where it is.
func (f *Flight) drivingOut() bool {
	return f.now.PiledS >= pileUpWaitS && f.Phase == PhaseTaxiing && !f.now.Paused && !f.Holding()
}

// drivesOutOf is whether the aircraft leaves without waiting for another one it
// is in a pile-up with. Only one that stands still is left like that, and of two
// that are both leaving, the First does not wait and the other may have to: they
// go one at a time.
func (f *Flight) drivesOutOf(n Neighbour) bool {
	return f.drivingOut() && f.piledWith(n) && n.State.GroundspeedKts < standingKts && !(n.DrivingOut && n.First)
}
