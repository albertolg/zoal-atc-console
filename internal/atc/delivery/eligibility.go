package delivery

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whether the aircraft asking is one this position clears out.
//
// Being on the Delivery frequency does not show that an aircraft is departing
// this field. Every element of a clearance is composed from the field, so
// issuing one to an aircraft elsewhere would be wrong.
//
// The gate refuses only on a position the console can see. An unknown position
// does not refuse the pilot. The model has no part in this decision.

const (
	// onTheFieldNM is how far from an airport's published reference point an
	// aircraft on the ground can be and still be on that airport. The farthest
	// taxiway at the largest fields is under three miles from it, and the rest
	// allows for an imprecise reference point.
	onTheFieldNM = 5.0
	// positionWindow is how old an ownship report may be and still say where the
	// aircraft is. The client reports several times a second, so this is not
	// about cadence: an aircraft is unlikely to depart or arrive unnoticed
	// within it.
	positionWindow = 2 * time.Minute
)

// placement is where the aircraft is, as far as this console can tell.
type placement string

const (
	placementHere      placement = "on_the_ground_here"
	placementAirborne  placement = "airborne"
	placementElsewhere placement = "on_the_ground_elsewhere"
	// placementUnknown is no position report, one that is too old, or a field
	// with no published reference point to measure against.
	placementUnknown placement = "position_unknown"
)

// clears reports whether a departure from this field is this aircraft's to be
// given. Only a placement the console is sure of refuses anybody.
func (p placement) clears() bool { return p == placementHere || p == placementUnknown }

// placed is where the aircraft is relative to the field this position works,
// and how far away it is when that is a number worth recording.
func placed(field contract.Airport, input contract.Input) (placement, float64) {
	world := input.World
	if world.ObservedAt.IsZero() || input.Since().Sub(world.ObservedAt) > positionWindow {
		return placementUnknown, 0
	}
	ownship := world.Ownship
	if ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0 {
		// Zero coordinates mean no position was reported.
		return placementUnknown, 0
	}
	if !ownship.OnGround {
		return placementAirborne, 0
	}
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		// The field has no reference point to measure against, which is not a
		// reason to refuse the pilot.
		return placementUnknown, 0
	}
	ownshipPosition := ownship.Position()
	distance := ownshipPosition.DistanceNM(field.Position())
	if distance > onTheFieldNM {
		return placementElsewhere, distance
	}
	return placementHere, distance
}

// ineligible is what Delivery says to somebody it cannot clear out of here, and
// the record of why.
//
// An airborne IFR pickup belongs to the radar controller, so an airborne pilot
// is sent to Departure. For an aircraft on the ground elsewhere the console
// does not know which airport it is at, so the pilot is told and asked.
func (m *Module) ineligible(ctx context.Context, rec *recorder, input contract.Input, field contract.Airport, where placement, distance float64) (contract.Outcome, error) {
	callsign := input.Flight.Callsign
	rec.Add(eventNotDepartingHere, notDepartingHere{
		Placement: string(where), Airport: field.ICAO,
		DistanceNM: math.Round(distance*10) / 10,
	})
	if where == placementAirborne {
		channel, published := m.positionsFor(ctx, input, contract.RoleDeparture)
		rec.Add(eventRedirected, redirected{To: string(contract.RoleDeparture), Published: published})
		return rec.instruct(input, contract.CategoryAdvisory, airborneWords(callsign, channel, m.standard(ctx, input)),
			append([]contract.Element{contract.Actionless(contract.ElementUnable)}, contract.ContactElements("", channel, 0)...))
	}
	return rec.speak(input, contract.CategoryAdvisory, notAtThisFieldWords(callsign, field))
}
