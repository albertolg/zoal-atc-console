package tower

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Aircraft not seen lately.
//
// Every other aircraft is where it was when it last reported, and a console that
// has fallen behind, or an aircraft whose link has dropped, can leave that most of
// a minute in the past. Nothing marks a picture that is late as a whole. So before
// a runway is given to anybody, an aircraft seen longer than oldSighting ago is
// judged by where it can be by now. One on the final can only be nearer. One that
// was turning onto it, or taxiing at the runway, may be there.
//
// This only ever holds a clearance back, and it is asked after everything that sends
// an aircraft around. A crossing whose hold is running out with the aircraft still at
// its line is decided on again with the same questions, and is cancelled if it could
// not be given. The wait ends with the next picture that shows the
// aircraft landed, gone or stopped. In a picture that stays late that is as many
// seconds late as the picture, and an aircraft that has gone quiet is dropped from
// it after two minutes.

const (
	// oldSighting is how long ago an aircraft can have been seen and still be
	// taken to be there. Aircraft report every two seconds or oftener and the
	// picture is a second behind, so an ordinary sighting is under five seconds old
	// and one at a busy console under nine. In ten an arrival flies less than half
	// a mile, which is what noRoomToLand allows for.
	oldSighting = longestCoast
	// turnDegPerSecond is a standard-rate turn, the fastest an airliner is flown
	// onto a final.
	turnDegPerSecond = 3.0
	// atThresholdMeters is how far out an arrival is put that may have landed since
	// it was seen: it still counts as on the final.
	atThresholdMeters = 10.0

	// reasonNotSeenLately is a runway refused for an aircraft that may be on it, or
	// on its final, by now.
	reasonNotSeenLately = "traffic_not_seen_lately"
)

// unseenFor is how long an aircraft has flown or taxied on since it was seen, or
// zero for one seen lately. It is measured to the decision and not to the picture,
// whose own time says nothing of the reports in it. Surveillance always says when
// it saw an aircraft, so one with no time is not taken to be old.
func unseenFor(input contract.Input, track contract.Track) time.Duration {
	if age := track.Age(input.Since()); age > oldSighting {
		return age
	}
	return 0
}

// byNow is the input with every arrival not seen lately moved in along its final
// as far as it can have flown. Arrivals slow down on the way in, so it is no
// nearer than that.
func byNow(on pavement, input contract.Input) contract.Input {
	if len(on.runway.Ends) != 2 {
		return input
	}
	tracks := make([]contract.Track, 0, len(input.World.Tracks))
	for _, track := range input.World.Tracks {
		if unseen := unseenFor(input, track); unseen > 0 {
			track = flownIn(on, track, unseen)
		}
		tracks = append(tracks, track)
	}
	input.World.Tracks = tracks
	return input
}

func flownIn(on pavement, track contract.Track, unseen time.Duration) contract.Track {
	for i, threshold := range on.runway.Ends {
		far := on.runway.Ends[1-i]
		out, inbound := outOnFinal(threshold, far, track, opposingLateralMeters)
		if !inbound {
			continue
		}
		flown := min(metersFlown(track, unseen), out-atThresholdMeters)
		if flown <= 0 {
			return track
		}
		// Toward the threshold itself, so that it never comes out beyond it.
		position := track.Position()
		now := position.Destination(position.BearingTo(threshold.Position()),
			position.DistanceNM(threshold.Position())*flown/out)
		track.LatitudeDeg, track.LongitudeDeg = now.LatitudeDeg, now.LongitudeDeg
		return track
	}
	return track
}

// outOnFinal is how far out an aircraft is on the final to threshold.
func outOnFinal(threshold, far contract.RunwayEnd, track contract.Track, lateral float64) (float64, bool) {
	alone := contract.Input{World: contract.WorldView{Tracks: []contract.Track{track}}}
	_, out, inbound := finalTo(threshold, far, alone, landingSequenceMeters, lateral)
	return out, inbound
}

func metersFlown(track contract.Track, flying time.Duration) float64 {
	return track.GroundspeedKts * metersPerNauticalMile / 3600 * flying.Seconds()
}

// notSeenLately is an aircraft that was neither on this runway nor on its final
// when it was last seen, long enough ago that it may be now. How far out it counts
// depends on what the runway is wanted for: an arrival is behind whoever is nearer
// on its own final, and a departure or a crossing is held for the distances it is
// held for anyway.
func (m *Module) notSeenLately(ctx context.Context, surface contract.Surface, on pavement, input contract.Input, purpose string) (contract.Track, bool) {
	threshold, far, found := ends(on)
	if !found {
		return contract.Track{}, false
	}
	outMeters, farMeters := float64(finalMeters), float64(finalMeters)
	switch purpose {
	case purposeArrival:
		outMeters, farMeters = outFrom(on, input.World.Ownship), 0
	case purposeLineUp:
		outMeters = landingClearanceMeters
	}
	elevation, known := m.fieldElevation(ctx, input)
	for _, track := range input.World.Tracks {
		unseen := unseenFor(input, track)
		if unseen == 0 || track.Motion != contract.MotionMoving {
			continue
		}
		if track.OnGround {
			if mayHaveEntered(on.runway, track, unseen) && !inTheSameLine(on, input.World.Ownship, track, purpose) {
				return track, true
			}
			continue
		}
		if track.VerticalSpeedFpm >= climbingFpm || known && tooHighToLand(on.runway, track, elevation) {
			continue
		}
		if mayHaveTurnedOn(surface, on, threshold, far, track, unseen, outMeters) ||
			mayHaveTurnedOn(surface, on, far, threshold, track, unseen, farMeters) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// holdForUnseen holds a departure short for an aircraft not seen lately. It may be
// nowhere near by now, so the pilot is told of no traffic.
func holdForUnseen(rec *recorder, input contract.Input, on pavement, track contract.Track) (contract.Outcome, error) {
	rec.Add(eventRunwayRefused, runwayRefused{Pavement: on.name, Reason: reasonNotSeenLately, HeldBy: track.Callsign})
	rec.Add(eventDepartureHeldShort, departureHeldShort{Runway: on.spoken, Pavement: on.name, Reason: reasonNotSeenLately})
	return rec.instruct(input, contract.CategoryInstruction,
		holdShortWords(input.Flight.Callsign, on.spoken, nil), holdShort(on.spoken))
}

// outFrom is how far short of the threshold an arrival is, along the final.
func outFrom(on pavement, ownship contract.AircraftState) float64 {
	threshold, far, found := ends(on)
	if !found {
		return 0
	}
	from := threshold.Position()
	return max(0, -alongFrom(threshold, from.BearingTo(far.Position()), ownship.Position()))
}

// mayHaveEntered is an aircraft that was taxiing at the runway. One stopped short
// of it is taken to be there still: it goes on only when it is cleared to, and the
// runway authority knows of that.
func mayHaveEntered(runway contract.Runway, track contract.Track, unseen time.Duration) bool {
	from := track.Position()
	to := from.Ahead(track.GroundTrackDeg, track.GroundspeedKts, unseen)
	meters, measurable := metersFromRunway(runway, stateAt(to))
	return measurable && meters <= halfWidthMeters(runway) || goesAcross(runway, from, to)
}

// inTheSameLine is an aircraft that was taxiing up to the runway where this one is
// waiting for it, or for a departure behind it, and so not at any place ahead of it.
// Who is first in a line is asked elsewhere, and one that was first and has gone
// had the runway from the authority.
func inTheSameLine(on pavement, ownship contract.AircraftState, track contract.Track, purpose string) bool {
	own, _, placed := besideRunway(on, ownship.Position())
	along, _, measured := besideRunway(on, track.Position())
	if !ownship.OnGround || !placed || !measured {
		return false
	}
	ahead := along - own
	return ahead <= queueMeters && (purpose != purposeCrossing || ahead >= -queueMeters)
}

// mayHaveTurnedOn is an aircraft not on the final to threshold when it was seen
// that has had the time to turn and fly to the last meters of it. One lined up with
// another runway is landing there. One past the threshold and going the way
// arrivals go is leaving.
func mayHaveTurnedOn(surface contract.Surface, on pavement, threshold, far contract.RunwayEnd, track contract.Track, unseen time.Duration, meters float64) bool {
	from := threshold.Position()
	landing := from.BearingTo(far.Position())
	off := angleBetween(track.GroundTrackDeg, landing)
	past := alongFrom(threshold, landing, track.Position())
	if meters <= 0 || off < 90 && past >= 0 || onAnotherFinal(surface, on.runway, track) ||
		off <= finalAlignedDeg && onParallelFinal(surface, on.runway, track, 0) {
		return false
	}
	if _, inbound := outOnFinal(threshold, far, track, finalLateralMeters); inbound {
		return false
	}
	turning := time.Duration(math.Max(0, off-finalAlignedDeg) / turnDegPerSecond * float64(time.Second))
	if turning >= unseen {
		return false
	}
	at := track.Position()
	outermost := from.Destination(landing+180, meters/metersPerNauticalMile)
	return at.MetersFromSegment(from, outermost) <= metersFlown(track, unseen-turning)+finalLateralMeters
}

// onAnotherFinal is an aircraft established on the final to a runway that is not
// laid the same way as this one.
func onAnotherFinal(surface contract.Surface, runway contract.Runway, track contract.Track) bool {
	for _, other := range surface.Runways {
		if len(other.Ends) != 2 || parallel(pavement{runway: runway}, pavement{runway: other}) {
			continue
		}
		for i, threshold := range other.Ends {
			far := other.Ends[1-i]
			from := threshold.Position()
			if _, inbound := outOnFinal(threshold, far, track, finalLateralMeters); inbound &&
				angleBetween(track.GroundTrackDeg, from.BearingTo(far.Position())) <= establishedDeg {
				return true
			}
		}
	}
	return false
}

// goesAcross reports a runway that lies across the straight way between two places.
func goesAcross(runway contract.Runway, from, to geo.Point) bool {
	if len(runway.Ends) != 2 {
		return false
	}
	way := contract.Runway{Ends: []contract.RunwayEnd{
		{LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg},
		{LatitudeDeg: to.LatitudeDeg, LongitudeDeg: to.LongitudeDeg},
	}}
	return sideOf(runway, from)*sideOf(runway, to) < 0 &&
		sideOf(way, runway.Ends[0].Position())*sideOf(way, runway.Ends[1].Position()) < 0
}
