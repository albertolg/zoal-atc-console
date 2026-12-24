package center

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The rest of the climb, which this position is the one to give.
//
// A departure leaves the gate cleared to a level its own terminal facility
// owned and told to expect the filed cruise some minutes later. That "expect"
// is not manners: it names a promise, and the controller who keeps it is
// whoever takes the aircraft next. A pilot who has to ask for the level their
// clearance already told them to expect has been handed to a controller who did
// not read their strip.
//
// So a departure checking in is answered "radar contact, climb and maintain
// flight level three four zero" where the strip says that is where it is going
// and this position owns the sky to get there. Bounded by exactly the two rules
// a requested climb is bounded by, because it is the same decision: the
// published boundary says whether the level is this controller's to give, and
// 4-5-2 says whether it is the right one for the direction of flight.

// climbing is the level this position should give an aircraft checking in, and
// whether there is one.
//
// Zero and false in every case where there is nothing to give: no strip, no
// cruise written on it, an aircraft already at or above it, a level this
// position does not own, or a wrong-direction level. None of those is an error
// and none of them says anything on the radio — the pilot keeps the clearance
// they have and may still ask.
func (m *Module) climbing(ctx context.Context, state State, input contract.Input) (int, int, string, bool) {
	if state.Assigned != nil && state.Assigned.ID != handedID {
		// This position has already assigned a level and is not going to
		// reassign it on a second check-in. A level that came with the
		// handoff is the last position's, and the rest of the climb is still
		// owed: the sector below hands up at its top for exactly this.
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
		// would had the pilot asked (C87); the hand-up near that top keeps
		// the promise. Toronto's sectors left ACA252 at 11,900 feet with
		// "radar contact" and nothing more, and FL380 filed.
		own, found := m.nearestOwnLevel(ctx, input, cruise, m.courseOfFlight(ctx, input))
		if !found {
			return 0, 0, "", false
		}
		cruise, expect = own, next
	}
	// Separated from everybody, or as far toward it as is (5-5-4, 4-5-1). What
	// is left is owed, and given when the traffic is clear.
	level, held := m.clearLevel(ctx, state, input, cruise)
	if held == heldByNothing {
		return cruise, 0, expect, true
	}
	return level, cruise, "", level > 0
}

// owedCruise is the level the strip promised this aircraft and it has not yet
// been given: the filed cruise, or the level a climb via a SID said to
// expect, a thousand feet lower where that is the wrong way for the
// direction of flight. Nothing where nothing is owed: no strip, no level on
// it, an aircraft already there, or an arrival whose descent has begun.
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
		// minutes after departure". The SID takes the aircraft to its top
		// altitude and no further; the rest is a promise, and keeping it is
		// the next radar controller's job. Out of Cincinnati AC21 checked in
		// with Indianapolis Center at 10,600 feet on the HAGOL5 and heard
		// "radar contact" and nothing else, all the way to FL370 (C51).
		cruise = strip.AltitudeFt
	}
	if cruise <= 0 {
		// A strip with no cruise on it is one whose assigned level is the whole
		// clearance: there is no promise outstanding.
		return 0, false
	}
	if float64(cruise) <= input.World.Ownship.AltitudeFtMSL {
		// They are already there, or above it.
		return 0, false
	}
	if state.DescendVia {
		return 0, false
	}
	if plan, planned := m.planArrival(ctx, input); planned && plan.dueInNM <= 0 {
		// The arrival's descent is due, so the climb to cruise is no longer
		// owed. Toronto Center gave ACA122 "climb and maintain flight level
		// three six zero" on its check-in at FL355, and "descend via the IMEBA
		// niner arrival" two seconds later.
		return 0, false
	}
	if wrongDirection(cruise, m.courseOfFlight(ctx, input)) {
		// The level they filed is not one they may fly in the direction they
		// are going, and the level a thousand feet below it is. That is what a
		// controller climbs them to: a pilot left at the top of the SID with
		// nothing said is chasing a climb they were promised. Out of Hanoi AC21
		// checked in at 15,400 feet tracking 174 magnetic with FL380 filed,
		// heard "radar contact" and nothing more, and was given FL370 when it
		// asked (C68).
		cruise -= 1000
		if float64(cruise) <= input.World.Ownship.AltitudeFtMSL {
			return 0, false
		}
	}
	return cruise, true
}

// handUpWithinFt is how far below the top of its climb here an aircraft owed
// a level in the sky above is handed up to the position that owns it.
const handUpWithinFt = 2000

// handingUp is the position above that owns the level this aircraft is still
// owed, once it is nearing the top of what this position gave it.
//
// A low sector's sky stops at a level, not a line. The lookahead projects the
// aircraft at the level it was sent to, so an aircraft levelling off at this
// position's top never enters the sky above and is never handed on: under
// Toronto's sectors ACA252 was told "climb and maintain one six thousand,
// expect higher from Toronto Center" and nothing told it to call Toronto
// Center. The transfer is made before the boundary (FAA JO 7110.65 5-4-5),
// and the position above gives the climb on check-in.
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
