package motion

// Neighbour is another aircraft as one taxiing beside it sees it: where it is,
// and the route it still has to taxi, as far ahead as one aircraft follows
// another. Ahead is nil for an aircraft that is not taxiing.
//
// Piloted is an aircraft a person flies, which this console knows only by
// what it reports. Nothing here decides what it does, so nothing may count on
// it waiting: an aircraft this console flies stops for one in its lane
// whichever way it faces and whichever of the two is nearer the junction.
//
// LiningUp is one taxiing onto the runway it departs from.
//
// DrivingOut is one leaving a pile-up (pileup.go), and First whether it goes
// before this aircraft when both are: whoever shows aircraft to each other
// says so, the same way round for both.
//
// Parked is one on its stand, which is in nobody's way.
//
// GivingWay is the way on of one standing at GivingWayAt for other traffic, and
// nil for any other (giveway.go). First decides between two of those as well.
type Neighbour struct {
	FlightID   string
	State      State
	Ahead      []Point
	Piloted    bool
	LiningUp   bool
	Parked     bool
	DrivingOut bool
	First      bool

	GivingWay   []Point
	GivingWayAt Point
}

// Neighbour is this aircraft as the others around it see it.
func (f *Flight) Neighbour() Neighbour {
	n := Neighbour{State: f.State, Parked: f.Phase == PhaseParked}
	if f.Phase == PhaseTaxiing && f.taxi != nil {
		n.Ahead = f.taxi.ahead(f.State.Position, FollowM)
		n.LiningUp = f.now.LiningUp
		n.DrivingOut = f.drivingOut()
		if n.GivingWay = f.standsGivingWay(); n.GivingWay != nil {
			n.GivingWayAt = *f.taxi.now.GiveWay
		}
	}
	return n
}

// Traffic is the other aircraft around this one, as they were last stepped.
// A taxi keeps its distance from those on the ground ahead of it; nothing
// else reads them.
func (f *Flight) Traffic(others []Neighbour) { f.traffic = others }

const (
	// FollowM is how close behind another aircraft on the ground a taxi
	// stops, centre to centre: two airliners' half lengths and a gap.
	FollowM = 80.0
	// followLaneM is how far either side of the nose another aircraft is
	// still in the way: one taxiway, not the next one over.
	followLaneM = 25.0
	// followSameWayDeg is how nearly the aircraft ahead has to face the same
	// way to be followed. One facing this one is only stopped for while it stands
	// (standoff.go).
	followSameWayDeg = 90.0
	// alongLegDeg is how nearly an aircraft on the route ahead has to face along
	// it to be going the same way.
	alongLegDeg = 45.0
	// turnOffDeg is how far a route turns from the way the aircraft faces before
	// the line off its nose is no longer where it is going.
	turnOffDeg = 45.0
	// turnOffM is how far past the place its route turns off a taxi still
	// watches off its nose: a length to turn in and a gap.
	turnOffM = 40.0
)

// closingOn is whether another aircraft on the ground is close ahead in this
// one's lane and facing the same way: the one it is following.
//
// The lane is the route still to taxi as well as the line off the nose. In a
// curve, an aircraft waiting past the bend is beside the line off the nose
// until the turn is done, which is too late to stop.
//
// An aircraft a person flies is waited for whichever way it faces and whichever
// is nearer the junction, because the person may not stop.
//
// Two aircraft this console flies must never wait on each other, so which of
// the two is ahead is judged the same way for both, off the nose and along the
// route still to taxi.
func (f *Flight) closingOn() bool {
	_, closing := f.following()
	return closing
}

// following is the aircraft closingOn stops for.
func (f *Flight) following() (Neighbour, bool) {
	var path []Point
	if f.taxi != nil {
		path = f.taxi.ahead(f.State.Position, FollowM)
	}
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround || f.drivesOutOf(neighbour) {
			continue
		}
		if !neighbour.Piloted && abs(AngleDiff(other.HeadingDeg, f.State.HeadingDeg)) > followSameWayDeg &&
			!goingAlong(path, other) {
			if f.standsAcross(neighbour, path) {
				return neighbour, true
			}
			continue
		}
		ahead, found := aheadM(f.State, path, f.now.LiningUp, other.Position)
		if !found {
			continue
		}
		if neighbour.Piloted {
			return neighbour, true
		}
		// Each is ahead of the other, as when two converge on a junction: the
		// nearer one goes and the other waits. If both waited, neither would
		// ever move.
		if back, sees := aheadM(other, neighbour.Ahead, neighbour.LiningUp, f.State.Position); sees &&
			(back > ahead || back == ahead && f.State.Position.LatitudeDeg < other.Position.LatitudeDeg) {
			continue
		}
		return neighbour, true
	}
	return Neighbour{}, false
}

// aheadM is how far ahead of s, at the nearer of off its nose and along the
// route it still has to taxi, p is.
func aheadM(s State, path []Point, liningUp bool, p Point) (float64, bool) {
	ahead, found := laneAheadM(s, p)
	if found && ahead > noseM(s, path, liningUp) {
		found = false
	}
	if along, onRoute := pathAheadM(path, p); onRoute && (!found || along < ahead) {
		ahead, found = along, true
	}
	return ahead, found
}

// goingAlong is whether an aircraft is on a leg of path and facing the way the leg
// goes: one that has already turned a corner this aircraft has yet to reach. Past a
// right angle it can face more than followSameWayDeg from this aircraft's nose.
func goingAlong(path []Point, other State) bool {
	for i := 1; i < len(path); i++ {
		leg := DistanceNM(path[i-1], path[i]) * MetresPerNM
		if leg < 1 {
			continue
		}
		if _, in := inLaneM(path[i-1], path[i], other.Position, leg); in &&
			abs(AngleDiff(other.HeadingDeg, BearingDeg(path[i-1], path[i]))) <= alongLegDeg {
			return true
		}
	}
	return false
}

// noseM is how far off the nose the lane is watched: all of FollowM, or to a
// little past where the route turns off. An aircraft that turns off never reaches
// one standing beyond the turn, and waiting for that one would hold it for as long
// as the other stood there. What stands on the leg after the turn is on the route.
//
// An aircraft lining up watches its nose only to the turn itself. The one at the
// next entry stands just past it, and may be waiting for this one to go.
func noseM(s State, path []Point, liningUp bool) float64 {
	room := turnOffM
	if liningUp {
		room = 0
	}
	travelled := 0.0
	for i := 1; i < len(path); i++ {
		leg := DistanceNM(path[i-1], path[i]) * MetresPerNM
		if leg >= 1 && abs(AngleDiff(s.HeadingDeg, BearingDeg(path[i-1], path[i]))) > turnOffDeg {
			return min(FollowM, travelled+room)
		}
		travelled += leg
	}
	return FollowM
}

// laneAheadM is how far ahead of s p is, when it is in the lane off its
// nose within FollowM.
func laneAheadM(s State, p Point) (float64, bool) {
	return inLaneM(s.Position, Destination(s.Position, s.HeadingDeg, 1), p, FollowM)
}

// inLaneM is how far along the line from a through b p is, when it is within
// followLaneM of it, ahead of a and no more than within metres along.
func inLaneM(a, b, p Point, within float64) (float64, bool) {
	along := AlongTrackNM(a, b, p) * MetresPerNM
	if along <= 0 || along > within {
		return 0, false
	}
	if abs(CrossTrackNM(a, b, p))*MetresPerNM > followLaneM {
		return 0, false
	}
	return along, true
}

// pathAheadM is how far along path p is, when it is in the lane of one of
// its legs.
func pathAheadM(path []Point, p Point) (float64, bool) {
	travelled := 0.0
	for i := 1; i < len(path); i++ {
		leg := DistanceNM(path[i-1], path[i]) * MetresPerNM
		if leg >= 1 {
			if along, in := inLaneM(path[i-1], path[i], p, leg); in {
				return travelled + along, true
			}
		}
		travelled += leg
	}
	return 0, false
}
