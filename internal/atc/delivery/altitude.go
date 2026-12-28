package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How high this facility may clear an aircraft off its own runway.
//
// The altitude in a clearance is authority to climb, so a facility may only
// assign airspace it owns. FAA 7110.65 4-3-2 e.2 assigns the level the pilot
// asked for when it is available; e.3 assigns one as near to it as possible and
// says when to expect the rest. Delivery has no traffic picture, so it never
// picks a level to separate aircraft. It only reads the published boundaries
// through contract.Airspace.

const (
	// levelStepFt is the granularity a level is assigned at. Altitudes are
	// assigned in whole thousands.
	levelStepFt = 1000
	// ceilingFloorFt is where the walk starts for a field with no known
	// elevation. No clearance altitude below it is worth issuing.
	ceilingFloorFt = 1000
	// maxCeilingProbes bounds the walk when the dataset has no boundary over a
	// field.
	maxCeilingProbes = 45
)

// initialAltitude is the level this clearance assigns, and where it came from.
//
// Zero means the requested level is this facility's to give and the clearance
// carries it whole (e.2). A non-zero answer is always lower than the requested
// level.
//
// The lower of two limits wins: the airspace this facility owns, and
// publishedFt, the highest altitude the departure procedure allows. Clearing an
// aircraft above publishedFt would contradict the procedure it is being
// assigned. publishedFt is zero where the procedure publishes no limit.
func (m *Module) initialAltitude(ctx context.Context, field contract.Airport, input contract.Input, requestedFt, publishedFt int) (int, string) {
	ceiling, why := m.airspaceCeiling(ctx, field, input, requestedFt)
	if publishedFt <= 0 || publishedFt >= requestedFt || float64(publishedFt) <= field.ElevationFt {
		// No published limit, one that is not below the request, or one at or
		// below the field itself.
		return ceiling, why
	}
	if ceiling > 0 && ceiling <= publishedFt {
		return ceiling, why
	}
	return publishedFt, "published_by_the_departure_procedure"
}

// publishedStop is the highest altitude a departure procedure lets an aircraft
// reach off this runway and onto this transition, or zero where it publishes
// none.
//
// It is the highest "at", "at or below" or top of a "between" among the legs. A
// leg that ends on reaching an altitude is a climb through it and is left out.
// A floor above that limit means the procedure climbs past it, so there is no
// stop altitude.
//
// A "maintain" altitude printed only in the chart's text is not seen here,
// because ARINC 424 codes restrictions at fixes.
func publishedStop(procedure contract.Procedure, runway, transition string) int {
	if procedure.Kind != contract.ProcedureSID {
		return 0
	}
	ceiling, floor := 0, 0
	for _, leg := range procedure.Path(runway, transition) {
		if leg.AltitudeFt <= 0 || climbsToAnAltitude(leg.Path) {
			continue
		}
		switch leg.AltitudeRule {
		case "@":
			ceiling = max(ceiling, leg.AltitudeFt)
			floor = max(floor, leg.AltitudeFt)
		case "-", "B":
			ceiling = max(ceiling, leg.AltitudeFt)
		case "+":
			floor = max(floor, leg.AltitudeFt)
		}
	}
	if ceiling <= 0 || floor > ceiling {
		return 0
	}
	return ceiling
}

// publishedTop is the highest altitude a departure procedure names off this
// runway and onto this transition, under any rule, or zero where it names none.
// It is the lowest level an aircraft can be cleared to under ICAO's climb-via.
// A leg that ends on reaching an altitude is a climb through it and is left
// out.
func publishedTop(procedure contract.Procedure, runway, transition string) int {
	if procedure.Kind != contract.ProcedureSID {
		return 0
	}
	top := 0
	for _, leg := range procedure.Path(runway, transition) {
		if leg.AltitudeFt > 0 && !climbsToAnAltitude(leg.Path) {
			top = max(top, leg.AltitudeFt)
		}
	}
	return top
}

// namesNoAltitude reports a departure procedure known to publish no altitude off this
// runway and onto this transition. Without its legs nobody can say.
func namesNoAltitude(procedure contract.Procedure, runway, transition string) bool {
	return len(procedure.Path(runway, transition)) > 0 && publishedTop(procedure, runway, transition) == 0
}

// climbsToAnAltitude is a leg that ends where the aircraft reaches an altitude:
// CA, FA, VA and HA.
func climbsToAnAltitude(path string) bool {
	return len(path) == 2 && path[1] == 'A'
}

// airspaceCeiling is the highest level this facility owns over its own field
// below the requested one, and where it came from. Zero means the requested
// level is this facility's to give.
func (m *Module) airspaceCeiling(ctx context.Context, field contract.Airport, input contract.Input, requestedFt int) (int, string) {
	if m.airspace == nil || requestedFt <= 0 {
		// Without boundary data there is no basis to hold an aircraft down.
		return 0, ""
	}
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		// Zero coordinates mean the field's position is unset.
		return 0, ""
	}
	if !m.beyondThisFacility(ctx, field, input, requestedFt) {
		// The requested level is this facility's to assign (e.2).
		return 0, ""
	}

	ceiling := 0
	level := ceilingFloorFt
	if field.ElevationFt > 0 {
		level = (int(field.ElevationFt)/levelStepFt + 1) * levelStepFt
	}
	for probe := 0; probe < maxCeilingProbes && level < requestedFt; probe++ {
		switch {
		case !m.beyondThisFacility(ctx, field, input, level):
			ceiling = level
		case ceiling > 0:
			// Everything above belongs to another facility.
			return ceiling, "bounded_by_this_facility_airspace"
		}
		level += levelStepFt
	}
	if ceiling <= 0 {
		// The data says this facility owns nothing over its own field, so it is
		// not usable here and the pilot's request stands.
		return 0, "no_assignable_level_over_this_field"
	}
	return ceiling, "bounded_by_this_facility_airspace"
}

// beyondThisFacility reports whether a level over the field belongs to somebody
// other than the facility issuing this clearance.
//
// It asks about the column over the field, because the aircraft is still at the
// gate. It compares facilities rather than positions, because Delivery, Tower
// and the terminal positions at one airport share one facility's airspace.
//
// A terminal area counts whichever airport the boundary file names it after.
// One TRACON serves several fields, and requiring its identifier to match would
// stop the walk at the top of the tower's control zone.
//
// A level the boundary data cannot answer for is not treated as beyond the
// facility.
func (m *Module) beyondThisFacility(ctx context.Context, field contract.Airport, input contract.Input, altitudeFt int) bool {
	there, found, err := m.airspace.Controller(ctx,
		field.LatitudeDeg, field.LongitudeDeg, float64(altitudeFt))
	if err != nil || !found {
		return false
	}
	if there.ID != "" && there.ID == input.Station.ID {
		return false
	}
	if there.Facility != "" && there.Facility == input.Station.Facility {
		return false
	}
	switch there.Role {
	case contract.RoleApproach, contract.RoleDeparture:
		// The terminal area this field's departures climb into.
		return false
	}
	return true
}

// assigned is the level the aircraft was cleared to, which later positions work
// from.
//
// Under climb-via or a published climb the procedure assigns the levels, so the
// strip carries the cruise altitude and its flags say which kind of number it
// is.
func (c *Clearance) assigned() int {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb {
		return c.InitialFt
	}
	return c.AltitudeFt
}

// assignedIsFlightLevel reports whether the assigned level is said as a flight
// level.
func (c *Clearance) assignedIsFlightLevel() bool {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb {
		return c.InitialFlightLevel
	}
	return c.FlightLevel
}

// cruise is the filed level when it is above the level the aircraft was cleared
// to, and zero otherwise.
func (c *Clearance) cruise() int {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb && c.AltitudeFt > c.InitialFt {
		return c.AltitudeFt
	}
	return 0
}
