package tower

import (
	"context"
	"math"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Runway separation is a question about the moment the arrival crosses the
// threshold.
//
// FAA JO 7110.65 3-10-3 separates an arrival from another aircraft on the same
// runway "by ensuring that the arriving aircraft does not cross the landing
// threshold until" the other has landed and is clear of the runway, or has
// departed and crossed the runway end — or, airborne, is far enough down it
// (6,000 feet where either aircraft is Category III, which every airliner is).
// 3-10-6 lets the landing clearance be issued in anticipation, "if you observe
// the positions of the aircraft and determine that prescribed runway
// separation will exist when the aircraft crosses the landing threshold".
//
// This position used to ask a different question: is anything above the
// pavement while the arrival is inside two miles. Into Springfield on 14
// November AAL4393 was sent around at two miles because OZT282 was "on the
// runway" — 1,254 metres down it, 250 feet up and climbing at 65 knots, a slow
// departure that was past the far end before the arrival was one mile out. The
// height was never looked at, and the question was asked fifty seconds early.

const (
	// departureSeparationMeters is 3-10-3 b's 6,000 feet: how far down the
	// runway an airborne departure must be when the arrival crosses the
	// threshold, where either aircraft is Category III. It is the largest of
	// the three minima, and every arrival this console works is an airliner.
	departureSeparationMeters = 6000 * 0.3048
	// airborneAboveFieldFt is how high above the field a target must be to be
	// taken as airborne rather than on the pavement.
	airborneAboveFieldFt = 100
	// goAroundMeters is where an arrival with the runway still not clear is
	// sent around, rather than told to continue. 7110.65 sets no point; this
	// is about 300 feet on a three-degree path, above a Category I decision
	// height, so the pilot still has room to do it, and late enough that a
	// landed aircraft rolling out has had the time it needs to vacate.
	goAroundMeters = 1852
)

// landingTraffic is what keeps an arrival from landing: an aircraft on the
// runway that will not be separated from it at the threshold. An airborne
// departure that will be 6,000 feet down the runway, or past its end, by then
// is no longer in the way.
func (m *Module) landingTraffic(ctx context.Context, on pavement, input contract.Input) (contract.Track, bool) {
	elevation, known := m.fieldElevation(ctx, input)
	threshold, far, ends := thresholdAndEnd(on)
	for _, track := range input.World.Tracks {
		position := contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg}
		meters, measurable := metersFromRunway(on.runway, position)
		if !measurable || meters > occupiedMeters || holdingShort(on.runway, track, meters) || overflying(track, elevation, known) {
			continue
		}
		if known && ends && departedAhead(track, elevation, threshold, far, input.World.Ownship) {
			continue
		}
		return track, true
	}
	return contract.Track{}, false
}

// departedAhead is an airborne aircraft going away down the runway that will
// have the 3-10-3 b distance on this arrival when it crosses the threshold.
func departedAhead(track contract.Track, elevationFt float64, threshold, far contract.RunwayEnd, arrival contract.AircraftState) bool {
	if track.OnGround || track.AltitudeFtMSL-elevationFt < airborneAboveFieldFt {
		return false
	}
	thresholdPosition := threshold.Position()
	course := thresholdPosition.BearingTo(far.Position())
	if !contract.SameWay(track.GroundTrackDeg, course) {
		return false
	}
	length := thresholdPosition.SurfaceMeters(far.Position())
	needed := math.Min(departureSeparationMeters, length)
	down := alongFrom(threshold, course, track.Position())
	if down >= needed {
		return true
	}
	// Where it will be when the arrival reaches the threshold.
	toThreshold, _ := metersFromThreshold(threshold, course, arrival)
	if arrival.GroundspeedKts <= 0 || toThreshold <= 0 {
		return false
	}
	seconds := toThreshold / (arrival.GroundspeedKts * 1852 / 3600)
	return down+track.GroundspeedKts*1852/3600*seconds >= needed
}

// alongFrom is how far past a threshold, along the runway, a point is.
func alongFrom(threshold contract.RunwayEnd, course float64, point geo.Point) float64 {
	thresholdPosition := threshold.Position()
	east, north := thresholdPosition.OffsetMeters(point)
	radians := course * math.Pi / 180
	return east*math.Sin(radians) + north*math.Cos(radians)
}

// metersFromThreshold is how far an arrival still has to fly to the threshold,
// along the final.
func metersFromThreshold(threshold contract.RunwayEnd, course float64, arrival contract.AircraftState) (float64, bool) {
	before := -alongFrom(threshold, course, arrival.Position())
	return before, before > 0
}

// thresholdAndEnd is the end the arrival lands at and the far end.
func thresholdAndEnd(on pavement) (threshold, far contract.RunwayEnd, ok bool) {
	if len(on.runway.Ends) != 2 {
		return contract.RunwayEnd{}, contract.RunwayEnd{}, false
	}
	first, second := on.runway.Ends[0], on.runway.Ends[1]
	if strings.EqualFold(contract.NormalizeRunway(second.Ident), contract.NormalizeRunway(on.spoken)) {
		return second, first, true
	}
	return first, second, true
}

// fieldElevation is the field's published elevation, which turns a target's
// altitude into a height above the runway.
func (m *Module) fieldElevation(ctx context.Context, input contract.Input) (float64, bool) {
	if m.airports == nil || input.Station.Facility == "" {
		return 0, false
	}
	field, found, err := m.airports.Airport(ctx, input.Station.Facility)
	if err != nil || !found {
		return 0, false
	}
	return field.ElevationFt, true
}
