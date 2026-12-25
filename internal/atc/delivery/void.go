package delivery

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Clearances with a void time.
//
// A tower releases its own departures. A field with no published Tower position
// has nobody to do that, so the clearance states when it becomes void and when
// the pilot must report their intentions.
//
// A passed void time withdraws only the authority to depart. The route, level
// and code still stand, so the clearance is marked void rather than deleted.

// voidWindow is how long after issue a clearance becomes void. Real void times
// follow a release window from the controlling agency, which this console does
// not have. Ten minutes allows time to start and taxi without leaving the
// clearance open for long.
const voidWindow = 10 * time.Minute

// intentionsWindow is how long after the void time the pilot has to report
// their intentions, so that airspace is not held for an aircraft that is not
// coming.
const intentionsWindow = 30 * time.Minute

// timerClearanceVoid fires when a clearance issued with a void time reaches it.
const timerClearanceVoid = "delivery.clearance_void"

// voidTimeID is the timer ID for one clearance's void time. It carries the
// clearance ID because a reissue sets a new timer without cancelling the old
// one.
func voidTimeID(clearanceID string) string { return clearanceID + ":void" }

func voidTimer(clearanceID string, at time.Time) contract.TimerChange {
	return contract.TimerChange{ID: voidTimeID(clearanceID), Kind: timerClearanceVoid, Deadline: at}
}

// released reports whether this field releases its own departures, which it
// does when it publishes a Tower position.
func (m *Module) released(ctx context.Context, input contract.Input) bool {
	_, published := m.positionsFor(ctx, input, contract.RoleTower)
	return published > 0
}

// expired handles the void time arriving. An aircraft that has left needs
// nothing said. One still on the ground loses permission to depart, but the
// clearance itself stays.
func (m *Module) expired(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	if state.Clearance == nil || state.Clearance.VoidAt.IsZero() {
		return rec.Silent("delivery_no_clearance_with_a_void_time")
	}
	clearance := *state.Clearance
	if input.Timer.ID != voidTimeID(clearance.ID) {
		// The clearance has since been reissued and has its own void time.
		return rec.Silent("delivery_void_timer_superseded")
	}
	if clearance.Void {
		return rec.Silent("delivery_clearance_already_void")
	}
	if airborne(input) {
		// They left in time, so nothing is said or withdrawn.
		rec.Add(eventClearanceVoid, clearanceVoid{ID: clearance.ID, Departed: true})
		return rec.Silent("delivery_departed_before_the_void_time")
	}

	rec.Add(eventClearanceVoid, clearanceVoid{ID: clearance.ID})
	if !input.OnFrequency() {
		// The clearance is void whether or not the pilot hears it, and nobody is
		// listening on this frequency.
		return rec.Silent("aircraft_not_addressable_on_delivery_frequency")
	}
	return rec.speak(input, contract.CategoryInstruction,
		voidExpiredWords(input.Flight.Callsign, clearance.VoidAt.Add(intentionsWindow)))
}

// airborne is whether the aircraft is seen in the air. Without a recent
// position report it is not, so the void time still applies.
func airborne(input contract.Input) bool {
	world := input.World
	if world.ObservedAt.IsZero() || input.Since().Sub(world.ObservedAt) > positionWindow {
		return false
	}
	ownship := world.Ownship
	if ownship.LatitudeDeg == 0 && ownship.LongitudeDeg == 0 {
		return false
	}
	return !ownship.OnGround
}
