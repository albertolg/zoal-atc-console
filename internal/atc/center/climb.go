package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The rest of the climb.
//
// A departure is cleared to a level its own terminal facility owns and told to
// expect the filed cruise later. The next radar controller has to give it,
// without being asked: "radar contact, climb and maintain flight level three
// four zero".
//
// It is bounded by the same two rules as a climb the pilot requests: the
// published boundary says whether the level is this controller's to give, and
// FAA JO 7110.65 4-5-2 says whether it is right for the direction of flight.

// climbing is the level this position should give an aircraft checking in, the
// cruise it falls short of because of traffic or terrain (zero if it does not),
// the position that gives higher where this one's sky stops below the cruise,
// and whether there is a level to give.
//
// There is none without a strip or a cruise on it, or for an aircraft already
// at or above it, or where no level here is this position's to give. Nothing is
// said about that on the radio: the pilot keeps the clearance they have and may
// still ask.
func (m *Module) climbing(ctx context.Context, state State, input contract.Input) (int, int, string, bool) {
	if state.Assigned != nil && state.Assigned.ID != handedID {
		// This position has already assigned a level and does not reassign it
		// on a second check-in. A level that came with the handoff is the last
		// position's, and the rest of the climb is still owed.
		return 0, 0, "", false
	}
	cruise, owed := m.owedCruise(ctx, state, input)
	if !owed {
		return 0, 0, "", false
	}
	expect := ""
	if next, elsewhere := m.elsewhere(ctx, input, cruise); elsewhere {
		// Somebody else's sky. A low sector under the centre's own levels
		// climbs the aircraft to its top and says who gives the rest, as it
		// would had the pilot asked; the hand-up near that top completes the
		// climb.
		own, found := m.nearestOwnLevel(ctx, input, cruise, m.courseOfFlight(ctx, input))
		if !found {
			return 0, 0, "", false
		}
		cruise, expect = own, next
	}
	// Separated from everybody, or as far toward it as is (5-5-4, 4-5-1). The
	// rest is given when the traffic is clear.
	level, held := m.clearLevel(ctx, state, input, cruise)
	if held == heldByNothing {
		return cruise, 0, expect, true
	}
	return level, cruise, "", level > 0
}

// owedCruise is the level the strip promised this aircraft and it has not yet
// been given: the filed cruise, the level a climb via a SID said to expect, or
// the only level on the strip, a thousand feet lower where that is the wrong
// way for the direction of flight. Nothing where nothing is owed: no strip, no
// level on it, an aircraft already there, or an arrival whose descent has begun.
func (m *Module) owedCruise(ctx context.Context, state State, input contract.Input) (int, bool) {
	if m.strips == nil {
		return 0, false
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard {
		return 0, false
	}
	cruise := strip.CruiseAltitudeFt
	if (strip.ClimbVia || strip.PublishedClimb) && cruise <= 0 {
		// Climbing via a SID, the strip's level is the one the clearance said
		// to expect: "climb via SID, expect flight level three seven zero ten
		// minutes after departure". The SID takes the aircraft only to its top
		// altitude, and the next radar controller gives the rest.
		cruise = strip.AltitudeFt
	}
	if cruise <= 0 && m.climbsToOnlyLevel(ctx, state, input, strip) {
		cruise = strip.AltitudeFt
	}
	if cruise <= 0 {
		return 0, false
	}
	if float64(cruise) <= input.World.Ownship.AltitudeFtMSL {
		// Already there, or above it.
		return 0, false
	}
	if state.DescendVia {
		return 0, false
	}
	if standing := state.Assigned; standing != nil && standing.Lowered && m.descentBegun(ctx, input, cruise) {
		// Brought down for its destination, by this position or the one that
		// handed it over, so the cruise is behind it.
		return 0, false
	}
	if plan, planned := m.planArrival(ctx, input); planned && plan.dueInNM <= 0 {
		// The arrival's descent is due, so the climb to cruise is no longer
		// owed. Without this a climb and "descend via" could be given moments
		// apart.
		return 0, false
	}
	if wrongDirection(cruise, m.courseOfFlight(ctx, input)) {
		// The filed level is wrong for the direction of flight, so the one a
		// thousand feet below is owed instead. Saying nothing would leave the
		// pilot at the top of the SID waiting for a climb they were promised.
		cruise -= 1000
		if float64(cruise) <= input.World.Ownship.AltitudeFtMSL {
			return 0, false
		}
	}
	return cruise, true
}

// climbsToOnlyLevel reports an aircraft with the only level on its strip still
// to climb to. A strip with no cruise beside its level is one where the two are
// the same (contract.Strip), and Departure may have stopped the climb short of
// it at the top of its own sky.
//
// An aircraft coming down, or already brought down for its destination, has
// that level behind it.
func (m *Module) climbsToOnlyLevel(ctx context.Context, state State, input contract.Input, strip contract.Strip) bool {
	ownship := input.World.Ownship
	if !strip.Cleared() || strip.AltitudeFt <= 0 {
		return false
	}
	if readout(ownship, strip.AltitudeFt) > float64(strip.AltitudeFt-levelToleranceFt) {
		return false
	}
	if ownship.VerticalSpeedFpm <= -trendingFpm {
		return false
	}
	if standing := state.Assigned; standing != nil && (standing.Lowered ||
		readout(ownship, standing.AltitudeFt) >= float64(standing.AltitudeFt+levelToleranceFt)) {
		// Brought down by the last position, or cleared to a level below it
		// and not yet started down.
		return false
	}
	return !m.descentBegun(ctx, input, strip.AltitudeFt)
}

// descentBegun reports an aircraft nearer its destination than where the
// descent from a level begins (descent.go). Where the destination's place is
// not known it answers no.
func (m *Module) descentBegun(ctx context.Context, input contract.Input, levelFt int) bool {
	_, field, _ := m.arrival(ctx, input)
	if field.LatitudeDeg == 0 && field.LongitudeDeg == 0 {
		return false
	}
	ownship := input.World.Ownship
	position := ownship.Position()
	descentNM := float64(max(levelFt-descentFloorFt, 0))/1000*milesPerThousandFt +
		ownship.GroundspeedKts*descentLead.Hours() + decelerationNM(ownship, descentFloorFt-1)
	return position.DistanceNM(field.Position()) <= handoffNM+descentNM
}

// handUpWithinFt is how far below the top of its climb here an aircraft owed
// a level in the sky above is handed up to the position that owns it.
const handUpWithinFt = 2000

// handingUp is the position above that owns the level this aircraft is still
// owed, once it is nearing the top of what this position gave it.
//
// A low sector's sky stops at a level, not a line. The lookahead projects the
// aircraft at the level it was sent to, so an aircraft levelling off at this
// position's top never enters the sky above and would never be handed on. The
// transfer is made before the boundary (FAA JO 7110.65 5-4-5), and the position
// above gives the climb on check-in.
func (m *Module) handingUp(ctx context.Context, state State, input contract.Input) (contract.StationView, bool) {
	standing := state.Assigned
	if standing == nil || standing.AltitudeFt <= 0 {
		return contract.StationView{}, false
	}
	if input.World.Ownship.AltitudeFtMSL < float64(standing.AltitudeFt-handUpWithinFt) {
		return contract.StationView{}, false
	}
	cruise, owed := m.owedCruise(ctx, state, input)
	if !owed || cruise <= standing.AltitudeFt {
		return contract.StationView{}, false
	}
	above, known := m.owner(ctx, input, float64(cruise))
	if !known || mine(above, input) || above.FrequencyHz == 0 ||
		(above.Role != contract.RoleCenter && above.Role != contract.RoleOceanic) {
		return contract.StationView{}, false
	}
	return above, true
}

// climbsIntoMine is an aircraft whose owed level is in this position's sky:
// one handed up from the sector below to be given the rest of its climb.
func (m *Module) climbsIntoMine(ctx context.Context, state State, input contract.Input) bool {
	cruise, owed := m.owedCruise(ctx, state, input)
	if !owed {
		return false
	}
	above, known := m.owner(ctx, input, float64(cruise))
	return known && mine(above, input)
}
