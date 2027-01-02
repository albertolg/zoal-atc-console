package motion

import (
	"math"
	"slices"
	"strings"
)

// Joining an arrival part of the way along it.
//
// An aircraft is often cleared via an arrival it is on already: one taken over in
// the air near the end of it, or one whose filed route runs along it. It flies on
// from where it is. The legs behind are not flown, or it would turn back for the
// first fix, up to seventy miles away.

// onArrivalNM is how far from an arrival's path an aircraft is still on it.
const onArrivalNM = 5.0

// JoinArrival notes the arrival the filed route ends with and the fix it joins it at.
// Cleared via that arrival, the aircraft flies it from there: the fixes before are on
// the arrival's chart and not on its route.
func (f *Flight) JoinArrival(name string, at Point) { f.now.FiledArrival, f.now.FiledJoin = name, at }

// clearedFrom is the legs of an arrival from the fix the aircraft comes onto it at:
// the one it is sent direct to, or else the one its filed route joins it at. All of
// them where neither is on it, and for an arrival other than the one filed.
func (f *Flight) clearedFrom(name string, legs []Leg) []Leg {
	if direct, sent := f.steerer.(*directLeg); sent {
		if at := legTo(legs, direct.fix); at >= 0 {
			left := slices.Clone(legs[at:])
			left[0].Path = "DF"
			return left
		}
	}
	if sameProcedure(name, f.now.FiledArrival) {
		if at := legTo(legs, f.now.FiledJoin); at >= 0 {
			return legs[at:]
		}
	}
	return legs
}

// legTo is the leg that ends at a fix, -1 where none does.
func legTo(legs []Leg, fix Point) int {
	return slices.IndexFunc(legs, func(leg Leg) bool { return endsAtFix(leg) && DistanceNM(leg.Fix, fix) < FixPassedNM })
}

// sameProcedure is whether two names are one procedure. The number in a name is its
// revision: a route recorded with WYNDE2 is cleared via WYNDE3.
func sameProcedure(a, b string) bool {
	unrevised := func(name string) string {
		return strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return -1
			}
			return r
		}, name)
	}
	return a != "" && strings.EqualFold(unrevised(a), unrevised(b))
}

// FlyArrival flies what is left of an arrival from where the aircraft is, and is
// the legs of that.
func (f *Flight) FlyArrival(legs []Leg) []Leg {
	left := f.leftOf(legs)
	f.Fly(left)
	// The filed route is let go of past the whole arrival, the part behind too.
	f.rejoinAfter(legs)
	return left
}

// leftOf is the legs of an arrival still to be flown, from the leg the aircraft is
// nearest; all of them for one that has not come to it. That is one nearest the first
// fix, or well off the path and either on its way to the first fix or not much farther
// from it than from the path.
func (f *Flight) leftOf(legs []Leg) []Leg {
	at := f.State.Position
	var ends []int // the legs that end at a fix
	for i, leg := range legs {
		if endsAtFix(leg) {
			ends = append(ends, i)
		}
	}
	if len(ends) < 2 {
		return legs
	}
	first := legs[ends[0]].Fix
	toFirst, begun := DistanceNM(at, first), f.behind(first)
	next, nearest := 0, toFirst
	for i := 1; i < len(ends); i++ {
		from, to := legs[ends[i-1]].Fix, legs[ends[i]].Fix
		along, away, ahead := AlongTrackNM(from, to, at), 0.0, i
		switch {
		case along <= 0:
			// Not on this leg yet: the one before ends where it starts.
			continue
		case along >= DistanceNM(from, to):
			away, ahead = DistanceNM(at, to), i+1
		default:
			away = math.Abs(CrossTrackNM(from, to, at))
		}
		if away <= nearest {
			next, nearest = ahead, away
		}
	}
	if next == 0 || nearest > onArrivalNM && (!begun || nearest > toFirst/2) {
		return legs
	}
	// One well along it does not turn back for a fix it has gone by to one side.
	for begun && next < len(ends) && f.behind(legs[ends[next]].Fix) {
		next++
	}
	if next == len(ends) {
		// Past the last fix: the heading the arrival ends on, or nothing.
		return legs[ends[next-1]+1:]
	}
	return legs[ends[next]:]
}

// behind is whether a place is behind the aircraft.
func (f *Flight) behind(p Point) bool {
	return math.Abs(AngleDiff(f.State.HeadingDeg, BearingDeg(f.State.Position, p))) > 90
}

// endsAtFix is whether a leg is flown to its fix. A heading flown until told
// otherwise names the fix it is flown from, or the field.
func endsAtFix(leg Leg) bool {
	switch leg.Path {
	case "IF", "DF", "TF", "CF", "RF", "AF":
		return leg.HasFix
	}
	return false
}
