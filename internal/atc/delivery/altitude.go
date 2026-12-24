package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How high this facility may clear an aircraft off its own runway.
//
// The altitude element of a clearance is not a wish and not a copy of the
// flight plan: it is authority to climb, and a facility may only give away sky
// it holds. Ottawa Terminal tops out at 12,500 feet, so "cleared to Hamilton,
// climb and maintain flight level three four zero" out of CYOW hands an
// aircraft twenty-one thousand feet of Montreal Centre's airspace before it has
// left the gate.
//
// 4-3-2 e is written for exactly this and in this order: e.2 assigns the level
// the pilot asked for, and e.3 assigns one as near as possible to it and says
// when to expect the rest. e.2 is first because it is right whenever the
// requested level is available — which is what this now asks rather than
// assumes.
//
// The old code assumed it always was, and said so: "Delivery assigns no
// altitude of its own. Which level is available is a traffic and procedure
// decision, and the console holds neither." Half of that has aged out.
// Delivery still holds no traffic picture, so it does not pick a level to
// separate anybody — but which sky this facility owns is published, and
// contract.Airspace has answered it since the radar positions needed the same
// question.

const (
	// levelStepFt is the granularity a level is assigned at. Altitudes are
	// assigned in whole thousands, so a ceiling found any finer could not be
	// said.
	levelStepFt = 1000
	// ceilingFloorFt is where the walk starts. Below the first thousand there
	// is no clearance altitude worth issuing, and a field's own elevation is
	// already above it in plenty of the world.
	ceilingFloorFt = 1000
	// maxCeilingProbes bounds the walk so a dataset with no boundary over a
	// field costs a bounded scan rather than one to the top of the atmosphere.
	maxCeilingProbes = 45
)

// initialAltitude is the level this clearance assigns, and where it came from.
//
// Zero means the requested level is this facility's to give and the clearance
// carries it whole, which is e.2 and the ordinary case at a field whose
// airspace reaches the filed cruise. A non-zero answer is always lower than the
// requested level.
//
// Two facts can hold an aircraft down and the lower one wins. The airspace is
// how high this facility may clear anybody; publishedFt is how high the
// departure it is being cleared out on lets it go, where the procedure says. A
// SID whose legs top out at or below a level is a SID an aircraft cannot fly
// above it, and clearing one to the top of the terminal area over a published
// "at or below nine thousand" contradicts the procedure in the same breath
// that assigns it. Where the file publishes no such limit — Ottawa's CYOW4 is
// a climb to 780 feet and then vectors — the airspace is the only fact there
// is, and every clearance off that field still says twelve thousand.
func (m *Module) initialAltitude(ctx context.Context, field contract.Airport, input contract.Input, requestedFt, publishedFt int) (int, string) {
	ceiling, why := m.airspaceCeiling(ctx, field, input, requestedFt)
	if publishedFt <= 0 || publishedFt >= requestedFt || float64(publishedFt) <= field.ElevationFt {
		// Nothing published, nothing below what they asked for, or a number
		// that is not a climb at all.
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
// It is read from the legs' own restrictions: an "at", an "at or below" and the
// top of a "between" each say the aircraft is not above that altitude there,
// and the highest of them is where the procedure stops. A leg that ends on
// reaching an altitude — a VA to 780 feet — is a climb through it rather than
// a limit, so it is left out whatever rule the file printed beside it. And a
// procedure that publishes a floor above its own highest limit climbs past it,
// so it has no stop altitude to give: the limit was one fix's, not the
// departure's.
//
// What this cannot read is the chart's own "maintain" line. ARINC 424 codes
// restrictions at fixes and not the instruction printed in a SID's text, and
// the simulator's data is that file — so Toronto's ANCOL5 says "at or below
// flight level two two zero" at GGUCE and Ottawa's CYOW4 says nothing at all.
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
// runway and onto this transition, at any rule: where an aircraft flying it is
// at the end, so the lowest level it can be cleared to under ICAO's climb-via.
// Zero where it names none. A leg that ends on reaching an altitude is a climb
// through it and is left out.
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
		// No boundary to read. A console that cannot see one has no basis to
		// hold an aircraft down, exactly as it has none to refuse a climb.
		return 0, ""
	}
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		// Null island is the unset zero value, not a field, which is how the
		// rest of this package reads it too.
		return 0, ""
	}
	if !m.beyondThisFacility(ctx, field, input, requestedFt) {
		// e.2. They asked for a level this facility owns, so they get it.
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
			// Out the top of this facility's airspace. Everything above belongs
			// to whoever owns the sky there.
			return ceiling, "bounded_by_this_facility_airspace"
		}
		level += levelStepFt
	}
	if ceiling <= 0 {
		// The boundary says this facility owns nothing over its own field at
		// any level it could assign. That is a dataset this clearance cannot
		// reason from, and the pilot's own request is the better answer.
		return 0, "no_assignable_level_over_this_field"
	}
	return ceiling, "bounded_by_this_facility_airspace"
}

// beyondThisFacility reports whether a level over the field belongs to somebody
// other than the facility issuing this clearance.
//
// Asked about the field rather than about the aircraft, because the aircraft is
// on the ground at the gate and the question is about the column it will climb
// through. Asked by facility rather than by position, because a clearance is
// the facility's: Delivery, Tower and the terminal positions at one airport are
// one facility's sky, and a departure clearance is not limited to the volume
// the delivery controller personally works.
//
// The terminal area counts whichever airport the boundary file filed it under.
// One TRACON serves several fields and the file has to choose a name for the
// volume: Ottawa's is published under CYND, the executive airport across the
// river. Requiring the identifier to match would stop this walk at the top of
// the tower's own control zone and clear a jet filed for the flight levels to
// three thousand feet, which is not an initial climb, it is a mistake with an
// altimeter setting after it. Departure learned the same lesson on the same
// field and decides it the same way.
//
// A level the boundary cannot answer for is not beyond it. A console that
// cannot see a boundary has no basis to hold an aircraft down, which is the
// same rule the radar positions apply to refusing a climb.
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

// assigned is the level this clearance actually cleared the aircraft to, which
// is what every position after this one works from.
//
// Under climb-via or a published climb the procedure assigns the levels and
// this controller assigned none, so the strip carries the cruise as it always
// did and the flags next to it say what kind of number it is.
func (c *Clearance) assigned() int {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb {
		return c.InitialFt
	}
	return c.AltitudeFt
}

// assignedIsFlightLevel is how the assigned level is said, which follows which
// level was assigned.
func (c *Clearance) assignedIsFlightLevel() bool {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb {
		return c.InitialFlightLevel
	}
	return c.FlightLevel
}

// cruise is where the flight is going, when that is not where it was cleared
// to. Zero when the two are the same, so a strip says nothing rather than
// saying it twice.
func (c *Clearance) cruise() int {
	if c.InitialFt > 0 && !c.ClimbVia && !c.PublishedClimb && c.AltitudeFt > c.InitialFt {
		return c.AltitudeFt
	}
	return 0
}
