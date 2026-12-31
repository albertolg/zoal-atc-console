package tower

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The departure ahead, when the one lined up behind it begins its roll.
//
// FAA JO 7110.65 3-9-6: a departure "does not begin takeoff roll until" the one ahead
// "has departed and crossed the runway end", or is airborne and 6,000 feet away "when
// either is a Category III aircraft". 3-9-5: "Takeoff clearance need not be withheld until
// prescribed separation exists if there is a reasonable assurance it will exist when the
// aircraft starts takeoff roll." So the question is about the start of the roll, and no
// later than that. Another country's order is not read this way: there the runway is clear
// when nothing is over it.

// anticipatesSeparation reports a departure that may be cleared for what will be so when
// it begins its roll. Only one on the runway is: one still to line up is seen again there.
func (m *Module) anticipatesSeparation(ctx context.Context, on pavement, input contract.Input) bool {
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	return measurable && meters <= onTheRunwayMeters && m.standard(ctx, input) == contract.StandardFAA
}

// flownByTheRoll is how far a track goes before a departure on the runway, cleared now,
// begins its roll.
func flownByTheRoll(track contract.Track) float64 {
	return track.GroundspeedKts * metersPerNauticalMile / 3600 * spoolingUpSeconds
}

// climbingAwayAhead reports a departure in the air that will be departureSeparationMeters
// from one so many meters behind it when that one begins its roll. An aircraft that is not
// climbing may be about to land.
func climbingAwayAhead(track contract.Track, elevationFt, heading, meters float64) bool {
	return !track.OnGround && track.AltitudeFtMSL-elevationFt >= airborneAboveFieldFt &&
		track.VerticalSpeedFpm >= climbingFpm && contract.SameWay(track.GroundTrackDeg, heading) &&
		meters > 0 && meters+flownByTheRoll(track) >= departureSeparationMeters
}
