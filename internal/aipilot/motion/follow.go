package motion

// Neighbour is another aircraft as one taxiing beside it sees it: where it is,
// and the route it still has to taxi, as far ahead as one aircraft follows
// another. Ahead is nil for an aircraft that is not taxiing.
//
// Piloted is an aircraft a person flies, which this console knows only by
// what it reports. Nothing here decides what it does, so nothing may count on
// it waiting: an aircraft this console flies stops for one in its lane
// whichever way it faces and whichever of the two is nearer the junction.
type Neighbour struct {
	State   State
	Ahead   []Point
	Piloted bool
}

// Neighbour is this aircraft as the others around it see it.
func (f *Flight) Neighbour() Neighbour {
	n := Neighbour{State: f.State}
	if f.Phase == PhaseTaxiing && f.taxi != nil {
		n.Ahead = f.taxi.ahead(f.State.Position, FollowM)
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
	// way to be followed. One facing this one is head on, and two that each
	// stopped for the other would stand there forever: that is Ground's
	// to sort out.
	followSameWayDeg = 90.0
)

// closingOn is another aircraft on the ground close ahead in this one's lane
// and facing the same way: the one it is following. At San Diego an A321 told
// to continue taxi rolled up the B763 waiting at the hold short and stopped
// inside it.
//
// The lane is the route still to taxi as well as the line off the nose. At Los
// Angeles UAL1768 came round the curve onto E17 toward SWA2527 waiting at the
// 06R hold line: off the nose it was beside the lane until the turn was done,
// by which time UAL1768 was inside it, and it stopped with its nose under the
// Southwest's tail.
//
// A real pilot is waited for the whole way. At Minneapolis on 10 December
// FFT2166 came down the parallel taxiway to the 30L hold line with DAL506
// stopped at it, saw nothing because it was shown only the console's own
// aircraft, and stopped inside the Delta. Head on or nearer the junction,
// the person may not stop, and an AI aircraft that went on because they
// should have is the one that hit them.
//
// Two aircraft facing the same way cannot each be ahead of the other, so no
// two taxis wait on each other. Which of two is ahead is asked the same way of
// both, off the nose and along the route still to taxi: into Toronto ROU1701
// found FJO67M along its route and asked whether FJO67M was waiting for it off
// FJO67M's nose alone, where it was not, while FJO67M found ROU1701 off its
// nose, and the two stood at the junction for ever.
func (f *Flight) closingOn() bool {
	var path []Point
	if f.taxi != nil {
		path = f.taxi.ahead(f.State.Position, FollowM)
	}
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround {
			continue
		}
		if !neighbour.Piloted && abs(AngleDiff(other.HeadingDeg, f.State.HeadingDeg)) > followSameWayDeg {
			continue
		}
		ahead, found := aheadM(f.State, path, other.Position)
		if !found {
			continue
		}
		if neighbour.Piloted {
			return true
		}
		// Each ahead of the other, as two converging on a junction are: the
		// one nearer it goes, and the other waits. Both waiting would be
		// forever.
		if back, sees := aheadM(other, neighbour.Ahead, f.State.Position); sees &&
			(back > ahead || back == ahead && f.State.Position.LatitudeDeg < other.Position.LatitudeDeg) {
			continue
		}
		return true
	}
	return false
}

// aheadM is how far ahead of s, at the nearer of off its nose and along the
// route it still has to taxi, p is.
func aheadM(s State, path []Point, p Point) (float64, bool) {
	ahead, found := laneAheadM(s, p)
	if along, onRoute := pathAheadM(path, p); onRoute && (!found || along < ahead) {
		ahead, found = along, true
	}
	return ahead, found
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
