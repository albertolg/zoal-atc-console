package approach

import (
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The gap before the turn onto final.
//
// Speed control keeps an interval; it cannot make one. Into Toronto on 15
// November AC122 was turned onto the 33L localizer with WS640, a B738 that was
// not a participant, turning onto the same final two miles ahead at the same
// altitude. WS640 was not yet on the course, so it was nobody's leader, and
// the two flew the approach 2.2 to 3.2 miles apart. WS640 landed, was still
// rolling when AC122 was at 860 feet, and Tower sent AC122 around.
//
// A controller does not turn an aircraft in until the one it will follow is
// far enough ahead: the radar minimum of three miles (FAA JO 7110.65 5-5-4)
// with the room it takes to clear the runway, which is what a mile more is at
// approach speed. So an aircraft on or joining the final within that distance
// either side of where this one would join it holds the turn: the arrival is
// extended, or orbited once, and turned in on a later tick when the gap is
// there.

const (
	// finalGapNM is how far apart along the final two arrivals have to be
	// when the second is turned on.
	finalGapNM = terminalMinimumNM + 1
	// joiningLateralNM is how far beside the final an aircraft can be and
	// still be joining it: a base leg's turn onto it.
	joiningLateralNM = 4.0
	// joiningFt is how far above or below this arrival an aircraft can be and
	// still be on the same approach, whatever else is known of it. Further
	// apart than that, one landing here is still on it (descendingTo).
	joiningFt = 2000.0
	// parallelFinalNM and alignedDeg are an aircraft established on another
	// runway's final: flying along this course, but this far or more beside
	// it. Toronto's 33L and 33R are a mile apart.
	parallelFinalNM = 0.75
	alignedDeg      = 15.0
)

// descendingTo is a track that is landing on this runway from out miles along
// its final, however far above or below this arrival it is: an arrival as far
// as the radar can tell, and no higher than one could be there and still get
// down.
//
// Height is no separation between two arrivals to one runway, because both
// end at its threshold. Into Los Angeles on 8 December SKW5390 at 7,800 feet
// and DAL996 at 3,000 were cleared onto the 06L final within a minute of each
// other, both 26 miles out. Each was past joiningFt from the other, so neither
// was in the other's gap, and they flew the final 0.4 miles apart to the
// threshold (A84).
func (f *final) descendingTo(track contract.Track, out float64) bool {
	return f.arriving(track) && track.AltitudeFtMSL <= f.glidepathFt(out)+joiningFt
}

// gapAhead is the aircraft on or turning onto this final too close to where
// this arrival would join it, and how far apart they are: along the final from
// where each is now, or in flying miles still to go.
//
// The second is what they will be apart on the final. Flown into Washington,
// an arrival still running out on its downwind was 4.6 miles along the final
// from one already on its way in, and was cleared: by the time it had turned
// round they were a mile apart (A86).
func (f *final) gapAhead(input contract.Input) (contract.Track, float64, bool) {
	ownship := input.World.Ownship
	ownOut, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	closest, closestGap, found := contract.Track{}, math.Inf(1), false
	for _, track := range input.World.Tracks {
		if !f.joinsWith(ownship, track) {
			continue
		}
		out, _ := f.position(track.LatitudeDeg, track.LongitudeDeg)
		gap := math.Abs(ownOut - out)
		if apart, counts := f.milesApart(ownship, track); counts {
			gap = min(gap, apart)
		}
		if gap < finalGapNM && gap < closestGap {
			closest, closestGap, found = track, gap, true
		}
	}
	return closest, closestGap, found
}

// turnsInClose reports a base that would bring this arrival onto final too
// close behind one already turning onto it, or in front of one on it. A downwind carried on opens the
// gap by two miles for every one.
func (f *final) turnsInClose(input contract.Input) bool {
	for _, track := range input.World.Tracks {
		if !f.joinsWith(input.World.Ownship, track) {
			continue
		}
		if apart, counts := f.milesApart(input.World.Ownship, track); counts && apart < finalGapNM {
			return true
		}
	}
	return false
}

// milesApart is the difference in flying miles between this arrival and a
// track joining the same final, where this is the one to make the room: it is
// behind, or the track is established on the final already.
func (f *final) milesApart(ownship contract.AircraftState, track contract.Track) (float64, bool) {
	state := trackState(track)
	behind := f.ownMiles(ownship) - f.flyingMiles(state, f.leastGate(state))
	_, left := f.position(track.LatitudeDeg, track.LongitudeDeg)
	established := math.Abs(left) <= onFinalLateralNM &&
		math.Abs(angleBetween(track.GroundTrackDeg, f.trueCourse)) <= onFinalDeg
	return math.Abs(behind), behind > 0 || established
}

// joinsWith reports a track on this final or turning onto it, at a height where
// it is on the same approach as this arrival.
func (f *final) joinsWith(ownship contract.AircraftState, track contract.Track) bool {
	if track.OnGround || track.AltitudeFtMSL <= 0 {
		return false
	}
	out, left := f.position(track.LatitudeDeg, track.LongitudeDeg)
	if math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL) > joiningFt && !f.descendingTo(track, out) {
		return false
	}
	if out <= 0 || math.Abs(left) > joiningLateralNM {
		return false
	}
	off := math.Abs(angleBetween(track.GroundTrackDeg, f.trueCourse))
	if off > convergingDeg {
		// Flying away from the field: not landing ahead of anybody.
		return false
	}
	// Established on a parallel runway's final is not on this one.
	return off > alignedDeg || math.Abs(left) < parallelFinalNM
}
