package motion

import (
	"math"
	"slices"
)

// The runways a taxi route stops short of, wherever their hold lines are.
//
// A route can begin past a hold line it names: an arrival off one of two close
// parallels stops between them, nearer the second than its line. The line is behind it
// and nothing on the route stops it, so it taxied over 08R at Miami (kmia/1, 27
// December 2026) before it had heard a crossing clearance. Such an aircraft stays where
// it is until it is cleared. One already on the runway, or too near to stop short of it,
// goes on and off it.
const (
	// runwayHalfM is half the width of a wide runway.
	runwayHalfM = 30.0
	// runwayClearM is how far from the centreline an aircraft that has been over a
	// runway is clear of it, tail and all.
	runwayClearM = 60.0
)

// RunwayStop is a hold short on a taxi route, and the runway it is of.
type RunwayStop struct {
	Hold   Point  `json:"hold"`
	Runway Runway `json:"runway"`
}

// offset is where p is by the runway, in metres: how far down it, and how far to one
// side of its centreline.
func (r *Runway) offset(p Point) (down, side float64) {
	far := Destination(r.Threshold, r.CourseDeg, 1)
	return AlongTrackNM(r.Threshold, far, p) * MetresPerNM, CrossTrackNM(r.Threshold, far, p) * MetresPerNM
}

// under is whether p is on the runway.
func (r *Runway) under(p Point) bool {
	down, side := r.offset(p)
	return math.Abs(side) <= runwayHalfM && down >= 0 && down <= r.LengthM
}

// between is whether the way from one place to the next goes onto the runway or over it.
func (r *Runway) between(from, to Point) bool {
	if r.under(to) {
		return true
	}
	fromDown, fromSide := r.offset(from)
	toDown, toSide := r.offset(to)
	if fromSide*toSide >= 0 {
		return false
	}
	down := fromDown + (toDown-fromDown)*fromSide/(fromSide-toSide)
	return down >= 0 && down <= r.LengthM
}

// runwayOf is the runway a hold short is of, where that is known.
func (t *Taxi) runwayOf(hold Point) (Runway, bool) {
	at := slices.IndexFunc(t.now.Stops, func(s RunwayStop) bool { return s.Hold == hold })
	if at < 0 || t.now.Stops[at].Runway.LengthM <= 0 {
		return Runway{}, false
	}
	return t.now.Stops[at].Runway, true
}

// stillShortOf is whether an aircraft is past the line of the hold numbered and the
// route from the point numbered on goes over its runway all the same, with room to stop
// before it. The way to a later hold short of the same runway is not over it.
func (t *Taxi) stillShortOf(s State, hold, next int) bool {
	line := t.now.Holds[hold]
	runway, known := t.runwayOf(line)
	if !known || t.nearestPoint(line) >= next || runway.under(s.Position) {
		return false
	}
	if _, side := runway.offset(s.Position); math.Abs(side)-brakingM(s.GroundspeedKts, 0) <= runwayHalfM {
		return false
	}
	from := s.Position
	for _, to := range t.now.Route[next:] {
		if runway.between(from, to) {
			return true
		}
		if slices.Contains(t.now.Holds[hold+1:], to) {
			if other, found := t.runwayOf(to); found && other == runway {
				return false
			}
		}
		from = to
	}
	return false
}

// leaving is whether the aircraft is on a runway its route goes over, or has been over
// it and is not clear of it yet.
func (t *Taxi) leaving(p Point) bool {
	return slices.ContainsFunc(t.now.Stops, func(stop RunwayStop) bool {
		down, side := stop.Runway.offset(p)
		_, line := stop.Runway.offset(stop.Hold)
		return stop.Runway.under(p) || side*line < 0 && math.Abs(side) <= runwayClearM && down >= 0 && down <= stop.Runway.LengthM
	})
}
