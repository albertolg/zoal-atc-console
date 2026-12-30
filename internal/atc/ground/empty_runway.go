package ground

import (
	"context"
	"math"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

const (
	// finalNM is how far out an aircraft landing keeps its runway in use. At a usual
	// speed on final it is there in a little over a minute, which is about what a
	// departure needs to change channel, be cleared and roll.
	finalNM = 3.0
	// finalOffsetMeters is how far beside the centreline an aircraft on final can be.
	// Parallel runways are further apart.
	finalOffsetMeters = 150.0
	// finalAcrossDeg is how far its track can be from the runway's direction.
	finalAcrossDeg = 20.0
)

// standsEmpty reports a runway with nobody on it, over it or about to land on it. What
// cannot be measured counts as in use, because the only thing decided from it is which
// call goes first.
func (m *Module) standsEmpty(ctx context.Context, input contract.Input, name string) bool {
	field, _ := m.field(ctx, input)
	if field == nil {
		return false
	}
	runway, found := field.surface.FindRunway(name)
	if !found || len(runway.Ends) != 2 {
		return false
	}
	for i := range input.World.Tracks {
		track := &input.World.Tracks[i]
		if track.FlightID != "" && track.FlightID == input.Flight.ID {
			continue
		}
		meters, measured := runway.MetersFrom(contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg})
		if !measured || meters <= incursionMeters || !track.OnGround && onFinal(runway, track) {
			return false
		}
	}
	return true
}

// onFinal reports an aircraft in the air lined up with either end of a runway and
// flying toward it. One climbing out flies away from it.
func onFinal(runway contract.Runway, track *contract.Track) bool {
	at := track.Position()
	for i, end := range runway.Ends {
		threshold := end.Position()
		if at.DistanceNM(threshold) > finalNM {
			continue
		}
		course := threshold.BearingTo(runway.Ends[1-i].Position())
		if headingDifference(track.GroundTrackDeg, course) > finalAcrossDeg {
			continue
		}
		east, north := at.OffsetMeters(threshold)
		sin, cos := math.Sincos(course * math.Pi / 180)
		if ahead, beside := east*sin+north*cos, east*cos-north*sin; ahead > 0 && math.Abs(beside) <= finalOffsetMeters {
			return true
		}
	}
	return false
}
