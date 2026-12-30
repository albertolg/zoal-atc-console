package approach

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The gap before the turn onto final.
//
// Speed control keeps an interval; it cannot make one. An aircraft is not
// turned in until the one it will follow is far enough ahead: the radar minimum
// of three miles (FAA JO 7110.65 5-5-4), and a mile more for the time it takes
// to clear the runway. An aircraft on or joining the final within that distance
// either side of where this one would join it holds the turn. The arrival is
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
	// independentFt is how far apart two parallels have to be for approaches to
	// them to be flown independently (FAA JO 7110.65 5-9-7).
	independentFt = 4300.0
)

// gapPicture is what the gap on a final is judged from: the traffic, and which of
// it, by track ID, is known to be landing on this runway.
type gapPicture struct {
	contract.Input
	landingHere map[string]bool
}

// descendingTo is a track that is landing on this runway from out miles along
// its final, however far above or below this arrival it is: an arrival as far
// as the radar can tell, and no higher than one could be there and still get
// down.
//
// Height is no separation between two arrivals to one runway, because both end
// at its threshold.
func (f *final) descendingTo(track contract.Track, out float64) bool {
	return f.arriving(track) && track.AltitudeFtMSL <= f.glidepathFt(out)+joiningFt
}

// gapAhead is the aircraft on or turning onto this final too close to where
// this arrival would join it, and how far apart they are: along the final from
// where each is now, or in flying miles still to go, whichever is less. The
// second is what they will be apart on the final: an arrival still running out
// on its downwind may be miles along the final from one on its way in and still
// join it right beside that one.
func (f *final) gapAhead(input gapPicture) (contract.Track, float64, bool) {
	ownship := input.World.Ownship
	ownOut, _ := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	closest, closestGap, found := contract.Track{}, math.Inf(1), false
	for _, track := range input.World.Tracks {
		if !f.joinsWith(ownship, track, input.landingHere[track.ID]) {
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
// close behind one already turning onto it, or in front of one on it. Carrying
// the downwind on opens the gap by two miles for every one.
func (f *final) turnsInClose(input gapPicture) bool {
	for _, track := range input.World.Tracks {
		if !f.joinsWith(input.World.Ownship, track, input.landingHere[track.ID]) {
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
// it is on the same approach as this arrival. LandingHere is a track known to be
// landing on this runway.
func (f *final) joinsWith(ownship contract.AircraftState, track contract.Track, landingHere bool) bool {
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
	// Flying along the course beside this final is established on a parallel
	// runway's, unless the aircraft is known to be landing here.
	return landingHere || off > alignedDeg || math.Abs(left) < parallelFinalNM
}

// gapFor is the picture the gap on a final is judged from: every track but the
// ones landing on a parallel far enough away for approaches independent of this
// one, with a thousand feet between them and this arrival. Those are separated
// from it while either turns on, and by their own final after that (FAA JO
// 7110.65 5-9-7).
//
// Known to be landing here is an arrival in this runway's sequence that the field
// gives this runway. One whose runway is not known is judged by how it flies: along
// the course beside the final it is a parallel's, and otherwise it is joining this
// one (joinsWith).
func (m *Module) gapFor(ctx context.Context, input contract.Input, f final) gapPicture {
	ownship := input.World.Ownship
	tracks := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		// Compared in the hundreds of feet the radar shows.
		apart := math.Round(math.Abs(track.AltitudeFtMSL-ownship.AltitudeFtMSL)/100) * 100
		if apart >= parallelRiseFt && f.joinsWith(ownship, track, false) && m.independent(ctx, input, f, m.landingOn(ctx, input, track)) {
			continue
		}
		tracks = append(tracks, track)
	}
	input.World.Tracks = tracks
	landingHere := map[string]bool{}
	for _, other := range m.sequence(ctx, input, f) {
		// The field is asked only where the answer changes anything.
		if f.joinsWith(ownship, other.track, true) && !f.joinsWith(ownship, other.track, false) {
			landingHere[other.track.ID] = m.landingOn(ctx, input, other.track) == f.runway
		}
	}
	return gapPicture{Input: input, landingHere: landingHere}
}

// independent is whether a runway is a parallel at least independentFt from this
// final.
func (m *Module) independent(ctx context.Context, input contract.Input, f final, runway string) bool {
	if runway == "" || runway == f.runway || m.surfaces == nil {
		return false
	}
	surface, found, err := m.surfaces.Surface(ctx, input.Station.Facility)
	if err != nil || !found {
		return false
	}
	for _, end := range parallelEnds(surface, f) {
		if contract.NormalizeRunway(end.Ident) == runway {
			_, left := f.position(end.LatitudeDeg, end.LongitudeDeg)
			return math.Abs(left)*metersPerNauticalMile/0.3048 >= independentFt
		}
	}
	return false
}

// landingOn is the runway the field gives another arrival, which is the one its
// own controller asks for (contract.Configuration); empty where it is not known.
func (m *Module) landingOn(ctx context.Context, input contract.Input, track contract.Track) string {
	if m.inUse == nil || track.FlightID == "" {
		return ""
	}
	query := contract.FiledQuery(ctx, m.plans, track.FlightID, input.Station.Facility, contract.RunwayQuery{
		Operation: contract.RunwayArrival, FlightID: track.FlightID, AircraftType: track.AircraftType})
	use, known, err := m.inUse.InUse(ctx, input.Station.Facility, query)
	if err != nil || !known {
		return ""
	}
	return contract.NormalizeRunway(use.Runway)
}

// followsClose is an arrival to this runway already turned in from this one's side,
// that will reach it less than finalGapNM ahead. A base given behind it ends in an
// extension.
//
// turnsInClose sees only aircraft already close beside the final, and this one may
// be at the start of its base. One still on its downwind holds nobody: which of two
// there is ahead changes with every turn. One from the other side is
// oppositeAhead's.
func (m *Module) followsClose(ctx context.Context, input contract.Input, f final) bool {
	ownship := input.World.Ownship
	_, left := f.position(ownship.LatitudeDeg, ownship.LongitudeDeg)
	own := f.ownMiles(ownship)
	for _, other := range m.sequence(ctx, input, f) {
		if other.miles >= own || own-other.miles >= finalGapNM {
			continue
		}
		_, across := f.position(other.track.LatitudeDeg, other.track.LongitudeDeg)
		turnedIn := math.Abs(angleBetween(other.track.GroundTrackDeg, f.trueCourse)) <= convergingDeg
		if turnedIn && math.Signbit(across) == math.Signbit(left) && m.landingOn(ctx, input, other.track) == f.runway {
			return true
		}
	}
	return false
}

// turnedOnAfter is how long after a base is decided the turn onto final comes: it is
// said, flown and brought in toward the course.
const turnedOnAfter = 40 * time.Second

// wouldBeTakenBack reports a base that the turn onto final would not follow. It asks the
// question the turn is held by (turnOnWaits), of where everybody will be when it is due:
// this arrival on the base, and the others down this final or as they are flying.
//
// Asked of the two in different ways, a base was given and the arrival sent back out of it
// before a minute was over. Carrying the downwind on opens the same gap with no words.
func (m *Module) wouldBeTakenBack(ctx context.Context, state State, input contract.Input, f final) bool {
	ownship := &input.World.Ownship
	base := f.baseHeading(*ownship)
	there := ownship.Vectored(base)(turnedOnAfter)
	ownship.LatitudeDeg, ownship.LongitudeDeg = there.LatitudeDeg, there.LongitudeDeg
	ownship.HeadingDeg, ownship.GroundTrackDeg = base, base
	tracks := make([]contract.Track, len(input.World.Tracks))
	for i, track := range input.World.Tracks {
		state := trackState(track)
		state.GroundspeedKts = track.GroundspeedKts
		way := f.onto(state)
		there, next := way(turnedOnAfter), way(turnedOnAfter+time.Second)
		track.LatitudeDeg, track.LongitudeDeg = there.LatitudeDeg, there.LongitudeDeg
		if track.GroundspeedKts > 0 {
			track.GroundTrackDeg = there.BearingTo(next)
		}
		tracks[i] = track
	}
	input.World.Tracks = tracks
	return m.turnOnWaits(ctx, state, input, f)
}
