package approach

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// An arrival past the end of its published arrival.
//
// Many arrivals end on a heading to fly until told otherwise. One that could not
// check in before it got there flies on over the field and away, for good, unless
// it is brought back from as far as one with no arrival to fly.

const (
	// towardFixDeg is how far off its track a fix of its arrival may be for an
	// aircraft to be on its way there.
	towardFixDeg = 45.0
	// pastArrivalFor is how long an aircraft past its arrival has to have flown
	// straight on: longer than a leg of a hold is flown.
	pastArrivalFor = 2 * time.Minute
)

// startNM is how close to the field this aircraft is given its way to final
// without having asked.
func (m *Module) startNM(ctx context.Context, state State, input contract.Input, field contract.Airport) float64 {
	if state.OffArrival || !m.flyingArrival(ctx, state, input, field) || m.pastArrival(ctx, state, input, field) {
		return routeStartNM
	}
	return vectorsStartNM
}

// pastArrival reports an aircraft that has flown on from its published arrival
// and away from the field: the end of it is behind, it is not near any of it nor
// headed for a fix on it, and it has flown straight for longer than in a hold.
//
// Not one climbing or on a missed approach, nor one bound for another field. An
// arrival that cannot be drawn is taken to be still flown.
func (m *Module) pastArrival(ctx context.Context, state State, input contract.Input, field contract.Airport) bool {
	ownship := input.World.Ownship
	if m.fixes == nil || state.OnMissed || state.MissedPending || ownship.VerticalSpeedFpm > climbingFpm ||
		state.Straight == nil || input.Since().Sub(state.Straight.Since) < pastArrivalFor {
		return false
	}
	here, track := ownship.Position(), flownTrack(ownship)
	offTrack := func(to geo.Point) float64 { return math.Abs(angleBetween(here.BearingTo(to), track)) }
	if offTrack(field.Position()) <= 90 {
		return false
	}
	if _, destination, _ := m.journey(ctx, input); destination != "" && !strings.EqualFold(destination, field.ICAO) {
		return false
	}
	arrival, filed := m.arrivalFor(ctx, input, field, handedArrival(state, field.ICAO))
	if !filed {
		return false
	}
	runway := state.Runway
	if runway == "" {
		runway, _ = m.runwayInUse(ctx, input)
	}
	past := false
	for _, entry := range append([]string{""}, arrival.Transitions...) {
		points, drawn := m.arrivalFixes(ctx, field, arrival.Path(runway, entry))
		if !drawn {
			return false
		}
		if len(points) == 0 {
			// Nothing is published for this way in alone.
			continue
		}
		if offTrack(points[len(points)-1]) <= 90 {
			return false
		}
		for i, fix := range points {
			if offTrack(fix) <= towardFixDeg ||
				here.MetersFromSegment(points[max(i-1, 0)], fix) <= arrivalLateralNM*metersPerNauticalMile {
				return false
			}
		}
		past = true
	}
	return past
}

// arrivalFixes is where the fixes along an arrival's path are. The heading it may
// end on has none: the file names the field itself there.
func (m *Module) arrivalFixes(ctx context.Context, field contract.Airport, legs []contract.ProcedureLeg) ([]geo.Point, bool) {
	var points []geo.Point
	near := field.Position()
	for _, leg := range legs {
		if leg.Fix == "" || leg.Path == "VM" {
			continue
		}
		fix, found, err := m.fixes.Fix(ctx, leg.Fix, near.LatitudeDeg, near.LongitudeDeg)
		if err != nil || !found {
			return nil, false
		}
		near = geo.At(fix.LatitudeDeg, fix.LongitudeDeg)
		points = append(points, near)
	}
	return points, true
}
