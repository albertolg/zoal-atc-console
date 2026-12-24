package delivery

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The clearance that stops being one at a stated time.
//
// A towered field does not normally give a pilot a void time: the tower is
// there, it releases the aircraft onto the runway, and the clearance stands
// until somebody says otherwise. A field with no tower has nobody to do that,
// so the clearance itself carries the limit — void if not off by a time, and
// tell somebody what you are doing if you are not.
//
// This console can tell the two apart without being told. A field publishes a
// Tower position or it does not, and `contract.Stations` is the same published
// fact every other decision here reads.
//
// The expiry is the part that has to be got right. A void time that has passed
// does not cancel the flight plan and does not cancel the route: what it
// withdraws is the authority to depart IFR, until a new release is given. So
// the clearance stays exactly where it is and is marked void, and a controller
// that modelled this by deleting the clearance would have thrown away the route,
// the level and the code that all still stand.

// voidWindow is how long after a clearance is issued it stops being one.
//
// A controller judgement rather than a published fact, like the "expect" time,
// and stated as one. Real void times are tied to a release window from the
// controlling agency, and this console has no release to tie one to; ten
// minutes is long enough for a pilot who has just copied a clearance to start
// and taxi, and short enough that the aircraft leaving on it is the aircraft
// the clearance was composed for.
const voidWindow = 10 * time.Minute

// intentionsWindow is how long after the void time the pilot has to say what
// they are doing. The second half of the phraseology exists so a facility that
// has held airspace for an aircraft finds out it is not coming.
const intentionsWindow = 30 * time.Minute

// timerClearanceVoid fires when a clearance issued with a void time reaches it.
const timerClearanceVoid = "delivery.clearance_void"

// voidTimeID is the deadline one clearance's void time is waiting on, fenced to
// that clearance for the same reason a readback deadline is: a reissue sets a
// new one without the old one having been cancelled in time.
func voidTimeID(clearanceID string) string { return clearanceID + ":void" }

func voidTimer(clearanceID string, at time.Time) contract.TimerChange {
	return contract.TimerChange{ID: voidTimeID(clearanceID), Kind: timerClearanceVoid, Deadline: at}
}

// released reports whether this field releases its own departures.
//
// A published Tower position is the whole of the question. Where there is one it
// puts aircraft on the runway and the clearance needs no time limit; where there
// is none, nobody does, and the clearance carries its own.
func (m *Module) released(ctx context.Context, input contract.Input) bool {
	_, published := m.positionsFor(ctx, input, contract.RoleTower)
	return published > 0
}

// expired is the void time arriving.
//
// Two aircraft reach it. One has gone, which is what the void time is for and
// needs nothing said; the other is still on the ground, and its clearance stops
// being authority to depart. The clearance itself stays: the route, the level
// and the code all still stand, and what the pilot has lost is permission to
// leave on them.
func (m *Module) expired(state State, input contract.Input) (contract.Outcome, error) {
	rec := &recorder{}
	if state.Clearance == nil || state.Clearance.VoidAt.IsZero() {
		return rec.Silent("delivery_no_clearance_with_a_void_time")
	}
	clearance := *state.Clearance
	if input.Timer.ID != voidTimeID(clearance.ID) {
		// A deadline set for a clearance that has since been reissued. The one
		// in force has a void time of its own and has not reached it.
		return rec.Silent("delivery_void_timer_superseded")
	}
	if clearance.Void {
		return rec.Silent("delivery_clearance_already_void")
	}
	if airborne(input) {
		// They went, which is what the time was for. Nothing is said and
		// nothing is withdrawn.
		rec.Add(eventClearanceVoid, clearanceVoid{ID: clearance.ID, Departed: true})
		return rec.Silent("delivery_departed_before_the_void_time")
	}

	rec.Add(eventClearanceVoid, clearanceVoid{ID: clearance.ID})
	if !input.OnFrequency() {
		// The clearance is void either way — a time passing is not something
		// the pilot has to hear for it to have passed — but there is nobody
		// listening here to tell.
		return rec.Silent("aircraft_not_addressable_on_delivery_frequency")
	}
	return rec.speak(input, contract.CategoryInstruction,
		voidExpiredWords(input.Flight.Callsign, clearance.VoidAt.Add(intentionsWindow)))
}

// airborne is the aircraft having left, as far as this console can tell.
//
// A report it does not have is not evidence of departure: an aircraft nobody can
// see has not demonstrably gone, and the void time is the safe thing to apply.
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
