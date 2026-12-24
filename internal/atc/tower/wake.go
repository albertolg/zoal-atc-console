package tower

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Wake turbulence behind a departure.
//
// Found by the four-aircraft convoy replay out of Ottawa: AC23 was cleared for
// takeoff about thirty seconds after AC24 lifted off from the same runway, both
// A330s, both heavy, with AC24 perhaps a mile and a half ahead (T13).
//
// The radar minima apply to an aircraft directly behind another (FAA JO
// 7110.65 5-5-4): four miles for a heavy behind a heavy, five for a medium and
// six for a light; behind a super, six, seven and eight. A tower provides them
// on departure by holding the next aircraft — lined up and waiting, or short of
// the runway — until the one ahead has the distance. Behind a medium or a light
// nothing more than the ordinary runway separation applies, which the occupant
// and the runway authority already give.
//
// Behind anything else, and behind those too, successive departures off one
// runway are separated by radar once airborne: one mile where the leader's
// course diverges by fifteen degrees or more immediately after takeoff, and the
// terminal minimum of three miles where it does not (FAA JO 7110.65 5-8-3,
// 5-5-4). At CYOW AC21, a heavy, was cleared off 32 behind an E195, a medium,
// with nothing between them but the runway; Departure's first call was the
// E195 at one o'clock, one mile, and its second a traffic alert. A departure
// counts as ahead while it is on the departure path, pointing the same way and
// below five thousand feet above the aircraft waiting to roll; anything higher
// or crossing the path is the radar controller's to separate, not a reason to
// hold an aircraft on the runway.
//
// The categories are ICAO Doc 8643's, through contract.WakeCategories: the
// leader's from the type its track reports, this aircraft's from the type its
// own telemetry reports. A leader whose type is not published imposes nothing,
// because nothing says what it is; a follower whose type is not published is
// taken as medium, the category most of an airline fleet is in.

const (
	// wakeLateralNM is how far either side of the extended centreline the
	// departure ahead can be and still be directly ahead: past that it has
	// turned off the departure path.
	wakeLateralNM = 2
	// wakeLookNM is as far ahead as any minimum reaches, and a little more.
	wakeLookNM = 10
	// metersPerNauticalMile converts the field's metres into the miles a
	// minimum is published in.
	metersPerNauticalMile = 1852.0
	// departureRadarNM and departureDivergingNM are the radar minima between
	// successive departures off one runway, on a common course and on courses
	// diverging by departureDivergingDeg or more (FAA JO 7110.65 5-8-3).
	departureRadarNM      = 3
	departureDivergingNM  = 1
	departureDivergingDeg = 15
	// departureAlignedDeg is how far off the runway's heading a track can be and
	// still be a departure ahead on its path rather than traffic crossing it.
	departureAlignedDeg = 45
	// departureCeilingFt is how far above the waiting aircraft a leader can be
	// and still be a departure just off the runway.
	departureCeilingFt = 5000
)

// departureRadarMinimumNM is the radar separation this departure needs behind
// a leader on its departure path, whose course differs from the one this
// aircraft will fly by divergenceDeg.
func departureRadarMinimumNM(divergenceDeg float64) float64 {
	if divergenceDeg >= departureDivergingDeg {
		return departureDivergingNM
	}
	return departureRadarNM
}

// Overtaking on a common course.
//
// Three miles at the moment of takeoff is not three miles two minutes later
// behind a slower aircraft. Out of CYUL AC21 left three miles behind a DH8D on
// the same course and was a mile behind it at Departure's first look. 5-8-3
// tells the controller to consider known aircraft performance when applying
// the initial separation, and a tower does it by holding a jet behind a slower
// aircraft for longer: the minimum still has to hold once the follower is up
// to speed and the departure controller has it.
//
// The follower's speed is the one a jet climbs at below 10,000 feet, the 250
// knots 14 CFR 91.117 and ICAO's equivalent limit it to, for an aircraft whose
// engine class is published as jet. Nothing is assumed for a turboprop or a
// piston behind something slower: their climb speeds overlap too much to
// reason about from a class, and the observed leader decides nothing then.
//
// A jet ahead is taken to climb at that speed too, whatever it is doing as it
// is seen. Out of Haneda the simulator's departures off 05 crossed the 34R
// departure path level at 1,900 feet and 160 knots, a mile and a half apart,
// and accelerated to 250 a few miles on. Taking 160 as their speed added three
// miles to every gap and held AC21 in position for minutes behind a stream it
// would never have closed on (T31). The performance 5-8-3 means is the type's,
// and a jet's is the follower's own.
const (
	jetClimbKts    = 250
	overtakeWithin = 2 * time.Minute
)

// climbSpeed is the speed this aircraft is taken to climb out at, or zero
// where its type does not say.
func (m *Module) climbSpeed(ctx context.Context, designator string) float64 {
	if m.sizes == nil {
		return 0
	}
	size, known := m.sizes.AircraftSize(ctx, strings.TrimSpace(designator))
	if !known || !strings.EqualFold(size.Engine, "jet") {
		return 0
	}
	return jetClimbKts
}

// overtakeNM is how much distance a follower at followerKts closes on a leader
// at leaderKts in the first minutes after takeoff.
func overtakeNM(followerKts, leaderKts float64) float64 {
	if followerKts <= 0 || leaderKts <= 0 || followerKts <= leaderKts {
		return 0
	}
	return (followerKts - leaderKts) * overtakeWithin.Hours()
}

// angleBetween is the smaller angle between two courses.
func angleBetween(a, b float64) float64 {
	return math.Abs(math.Mod(a-b+540, 360) - 180)
}

// runwayHeading is the true course from a runway's threshold to its far end.
func runwayHeading(threshold, far contract.RunwayEnd) (float64, bool) {
	thresholdPosition := threshold.Position()
	east, north := thresholdPosition.OffsetMeters(far.Position())
	if math.Hypot(east, north) == 0 {
		return 0, false
	}
	return math.Mod(math.Atan2(east, north)*180/math.Pi+360, 360), true
}

// wakeMinimumNM is the distance a follower needs behind a leader, by category,
// or zero where only ordinary runway separation applies.
func wakeMinimumNM(leader, follower contract.WakeCategory) float64 {
	switch leader {
	case contract.WakeSuper:
		switch follower {
		case contract.WakeHeavy:
			return 6
		case contract.WakeMedium:
			return 7
		case contract.WakeLight:
			return 8
		}
	case contract.WakeHeavy:
		switch follower {
		case contract.WakeHeavy:
			return 4
		case contract.WakeMedium:
			return 5
		case contract.WakeLight:
			return 6
		}
	}
	return 0
}

// wakeAhead is a departure ahead on this runway's departure path that this one
// is still inside the wake turbulence minimum of, or inside the radar minimum
// between successive departures. initial is the heading this aircraft will be
// given with its clearance, if any; otherwise it flies the runway heading.
func (m *Module) wakeAhead(ctx context.Context, input contract.Input, on pavement, initial initialHeading) (contract.Track, bool) {
	threshold, far, found := ends(on)
	if !found {
		return contract.Track{}, false
	}
	runwayHeading, found := runwayHeading(threshold, far)
	if !found {
		return contract.Track{}, false
	}
	unitEast := math.Sin(runwayHeading * math.Pi / 180)
	unitNorth := math.Cos(runwayHeading * math.Pi / 180)
	courseDeg := runwayHeading
	if initial.HeadingDeg > 0 {
		courseDeg = initial.TrueDeg
	}
	followerSpeed := m.climbSpeed(ctx, input.World.Ownship.AircraftType)

	follower := contract.WakeMedium
	if m.wake != nil {
		if category, known := m.wake.WakeCategory(ctx, input.World.Ownship.AircraftType); known {
			follower = category
		}
	}
	for _, track := range input.World.Tracks {
		if track.OnGround {
			continue
		}
		minimum := 0.0
		if m.wake != nil {
			if leader, known := m.wake.WakeCategory(ctx, strings.TrimSpace(track.AircraftType)); known {
				minimum = wakeMinimumNM(leader, follower)
			}
		}
		if track.AltitudeFtMSL-input.World.Ownship.AltitudeFtMSL < departureCeilingFt &&
			angleBetween(track.GroundTrackDeg, runwayHeading) <= departureAlignedDeg {
			divergence := angleBetween(track.GroundTrackDeg, courseDeg)
			radar := departureRadarMinimumNM(divergence)
			if divergence < departureDivergingDeg {
				radar += overtakeNM(followerSpeed, math.Max(track.GroundspeedKts, m.climbSpeed(ctx, track.AircraftType)))
			}
			minimum = math.Max(minimum, radar)
		}
		if minimum == 0 {
			continue
		}
		thresholdPosition := threshold.Position()
		x, y := thresholdPosition.OffsetMeters(track.Position())
		along := (x*unitEast + y*unitNorth) / metersPerNauticalMile
		across := math.Abs(x*unitNorth-y*unitEast) / metersPerNauticalMile
		if along <= 0 || along > wakeLookNM || across > wakeLateralNM {
			continue
		}
		if math.Hypot(along, across) < minimum {
			return track, true
		}
	}
	return contract.Track{}, false
}

// ends is the threshold a departure starts its roll from and the far end it
// rolls toward.
func ends(on pavement) (contract.RunwayEnd, contract.RunwayEnd, bool) {
	if len(on.runway.Ends) != 2 {
		return contract.RunwayEnd{}, contract.RunwayEnd{}, false
	}
	for i, end := range on.runway.Ends {
		if contract.NormalizeRunway(end.Ident) == contract.NormalizeRunway(on.spoken) {
			return end, on.runway.Ends[1-i], true
		}
	}
	return contract.RunwayEnd{}, contract.RunwayEnd{}, false
}
