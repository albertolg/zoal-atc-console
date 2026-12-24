package delivery

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Whether the aircraft asking is one this position clears out.
//
// Tuning a Delivery frequency was the whole of the evidence that somebody was
// departing this field, and it is evidence of neither half. An arrival still on
// the channel, a pilot who picked the wrong field's frequency and an airborne
// aircraft asking for a pickup all produce the same request, and all three used
// to get a normal departure clearance out of an airport they are not at.
//
// What makes it wrong is not the request but the clearance: every element of
// one is composed from this field. The procedure serves this field's runway in
// use, the altimeter is this field's own observation, the next channel is this
// field's Ground. Issued to an aircraft somewhere else, none of it is about
// them.
//
// A real controller sees less than this and takes the pilot's word for it,
// which is why the gate refuses only what the console can actually see. What
// the simulator has not said is not evidence, and an unknown position leaves
// the clearance where a controller would leave it — with the pilot who asked —
// while recording that nothing confirmed it. The judgement never touches this:
// the model reads language, and where an aircraft is is not something anybody
// said.

const (
	// onTheFieldNM is how far from an airport's published reference point an
	// aircraft on the ground can be and still be on that airport. The
	// reference point is the middle of the field; the longest walk from the
	// middle of the largest of them to the far end of a taxiway is under three
	// miles, and five is that with room for a reference point somebody drew
	// carelessly.
	onTheFieldNM = 5.0
	// positionWindow is how old an ownship report may be and still say where
	// the aircraft is now. The client reports one to five times a second, so
	// this is not a cadence allowance: it is how long a report stays true. An
	// aircraft on the ground two minutes ago has not departed without talking
	// to anybody, and one that was airborne has not arrived unnoticed.
	positionWindow = 2 * time.Minute
)

// placement is where the aircraft is, as far as this console can tell.
type placement string

const (
	placementHere      placement = "on_the_ground_here"
	placementAirborne  placement = "airborne"
	placementElsewhere placement = "on_the_ground_elsewhere"
	// placementUnknown is no position report, one too old to stand on, or a
	// field with no published reference point to measure one against. All
	// three are the console not knowing, which is different from the aircraft
	// not being here.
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
		// Null island is the absence of a report rather than a position, and
		// ingestion rejects it before it can be one.
		return placementUnknown, 0
	}
	if !ownship.OnGround {
		return placementAirborne, 0
	}
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		// The aircraft is on the ground somewhere and there is nothing to
		// measure that against. Refusing a departure because the dataset is
		// thin would be blaming the pilot for it.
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
// Airborne is a redirect because somebody does issue that clearance: an
// airborne IFR pickup belongs to the radar controller, and this field publishes
// which one. On the ground somewhere else there is nobody to name — the console
// cannot say which airport an aircraft is at, only that it is not at this one —
// so the pilot is told what was seen and asked.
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
