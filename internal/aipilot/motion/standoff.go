package motion

// An aircraft that stands in the way facing some other way. A crew does not taxi through
// it, whichever way it points: it stops short and waits for it to go, or for another
// route. At Denver arrivals stood across the taxiway beside the runway until they had a
// route, and one aircraft after another drove through them at 15 knots.
//
// Two that stand nose to nose would each wait for the other. Ground gives one of them
// another route. Where it has not after facedWaitS the First goes on and the other lets
// it, as both did at once before: nobody stands for ever because of this rule.
const facedWaitS = 600.0

// standsAcross is whether an aircraft that is not going this way stands in the lane ahead.
func (f *Flight) standsAcross(n Neighbour, path []Point) bool {
	if n.Parked || n.State.GroundspeedKts >= standingKts {
		return false
	}
	if _, found := aheadM(f.State, path, f.now.LiningUp, n.State.Position); !found {
		return false
	}
	return !(f.now.FacedS >= facedWaitS && !n.First && f.facedBy(n))
}

// facedBy is whether an aircraft would wait for this one as this one does for it.
func (f *Flight) facedBy(n Neighbour) bool {
	_, sees := aheadM(n.State, n.Ahead, n.LiningUp, f.State.Position)
	return sees && n.Ahead != nil
}

// countFacing counts the time stood with another that faces this one, from nothing again
// once that one is no longer in the way.
func (f *Flight) countFacing(dt float64) {
	path := f.taxi.ahead(f.State.Position, FollowM)
	for _, neighbour := range f.traffic {
		other := neighbour.State
		if !other.OnGround || neighbour.Piloted || neighbour.Parked || other.GroundspeedKts >= standingKts ||
			abs(AngleDiff(other.HeadingDeg, f.State.HeadingDeg)) <= followSameWayDeg || !f.facedBy(neighbour) {
			continue
		}
		if _, found := aheadM(f.State, path, f.now.LiningUp, other.Position); found {
			if f.State.GroundspeedKts < standingKts {
				f.now.FacedS += dt
			}
			return
		}
	}
	f.now.FacedS = 0
}
