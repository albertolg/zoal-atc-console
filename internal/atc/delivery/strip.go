package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What a clearance becomes once the aircraft has it.
//
// Everything Delivery decides has lived in private state, and the handoff to
// Ground carried three fields of it. The rest — the code, the level, the
// procedure, the route — never reached the positions that work the aircraft
// afterwards, so Departure had nothing to match a beacon code against and began
// from whatever altitude the pilot reported. The strip is that record, and it
// is public because it is not Delivery's business what Tower does with it.
//
// The board is written from the events the turn already produced rather than
// from a call at each branch. A controller grows new ways to withdraw a
// clearance — a cancellation, a radio failure, an emergency, a session that
// turned out to be somebody else's — and every one of them already says so in
// the journal. Deriving it means a new one cannot forget to take the clearance
// off the board.

// board applies this turn's decisions to the public departure record.
//
// retired is a clearance belonging to a flight session that has just ended,
// which leaves the board the same way a cancelled one does: the aircraft it
// belonged to is not the aircraft in front of this controller any more.
//
// A store that refuses or fails is recorded and does not fail the turn. The
// radio work is done by the time this runs, and a pilot who has been cleared
// must not have their turn dead-lettered because a record nobody is waiting on
// could not be written. The event is how an operator finds out.
func (m *Module) board(ctx context.Context, state State, input contract.Input, retired *Clearance, outcome *contract.Outcome) error {
	if m.strips == nil && m.codes == nil {
		return nil
	}
	rec := &recorder{}
	if retired != nil {
		// A clearance belonging to a flight that is over. It leaves the board,
		// and its code goes back: the aircraft it was reserved for is not the
		// aircraft in front of this controller now.
		m.take(ctx, rec, input, retired.ID, "session_ended")
		m.giveBack(ctx, rec, input, retired.Squawk, "session_ended")
	}
	for _, event := range outcome.Events {
		switch event.Kind {
		case eventTransmissionConfirmed:
			payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleDelivery, event)
			if err != nil {
				return err
			}
			if state.Clearance == nil || state.Clearance.ID != payload.ID {
				continue
			}
			// The aircraft has it: either the radio said so, or the pilot read
			// it back. Sticky, because the two can arrive in either order and a
			// delivery result must not un-read-back a clearance the pilot has
			// already repeated correctly.
			m.post(ctx, rec, state, input, payload.ReadBack || state.Clearance.ReadBack, false)

		case eventClearanceVoid:
			payload, err := contract.DecodeEvent[clearanceVoid](contract.RoleDelivery, event)
			if err != nil {
				return err
			}
			if payload.Departed || state.Clearance == nil || state.Clearance.ID != payload.ID {
				continue
			}
			// Not taken off the board. The route, the level and the code are
			// still what the aircraft is cleared to do, and a position reading
			// this needs to see that and that it may not depart on it.
			m.post(ctx, rec, state, input, state.Clearance.ReadBack, true)

		case eventClearanceWithdrawn:
			payload, err := contract.DecodeEvent[clearanceWithdrawn](contract.RoleDelivery, event)
			if err != nil {
				return err
			}
			m.take(ctx, rec, input, payload.ID, payload.Reason)
			// The code goes with the clearance. A pilot who cancelled is not
			// squawking it, an aircraft that never received the clearance never
			// heard it, and either way the next aircraft should be able to have
			// it. An amendment is not this: it issues a new clearance without
			// withdrawing the old one, and the aircraft keeps its code.
			if state.Clearance != nil && state.Clearance.ID == payload.ID {
				m.giveBack(ctx, rec, input, state.Clearance.Squawk, payload.Reason)
			}
		}
	}
	if rec.Err != nil {
		return rec.Err
	}
	outcome.Events = append(outcome.Events, rec.Events...)
	return nil
}

// giveBack returns a code to the pool and records having done it.
//
// A pool that refuses leaves a code reserved to a flight with no clearance
// until its lease runs out, which costs one code for a while and costs nobody a
// clearance. It is recorded rather than retried for the same reason the strip
// is: the radio work is already done.
func (m *Module) giveBack(ctx context.Context, rec *recorder, input contract.Input, code, reason string) {
	if m.codes == nil || code == "" {
		return
	}
	record := codeReleased{Code: code, Reason: reason}
	if err := m.releaseSquawk(ctx, input, code); err != nil {
		record.Issue = err.Error()
	}
	rec.Add(eventCodeReleased, record)
}

func (m *Module) post(ctx context.Context, rec *recorder, state State, input contract.Input, readBack, void bool) {
	if m.strips == nil {
		return
	}
	strip := publicStrip(*state.Clearance, input, readBack, void)
	posted, err := m.strips.Post(ctx, strip)
	record := stripPosted{ClearanceID: strip.ClearanceID, Posted: posted, ReadBack: readBack}
	switch {
	case err != nil:
		record.Issue = err.Error()
	case !posted:
		// Something newer is on the board. This console has been overtaken, and
		// the aircraft is flying a clearance somebody else issued.
		record.Issue = "superseded"
	}
	rec.Add(eventStripPosted, record)
}

func (m *Module) take(ctx context.Context, rec *recorder, input contract.Input, clearanceID, reason string) {
	if m.strips == nil || clearanceID == "" {
		return
	}
	record := stripWithdrawn{ClearanceID: clearanceID, Reason: reason}
	if err := m.strips.Withdraw(ctx, input.Flight.ID, clearanceID); err != nil {
		record.Issue = err.Error()
	}
	rec.Add(eventStripWithdrawn, record)
}

// publicStrip is the clearance as the next positions get to see it.
//
// Deliberately less than Delivery knows. What the pilot was asked, what was
// refused, how many reminders went out and which elements came off the filed
// plan are this controller's own business; what the aircraft is cleared to do
// is everybody's.
func publicStrip(clearance Clearance, input contract.Input, readBack, void bool) contract.Strip {
	issued := clearance.IssuedAt
	if void {
		// The fence is the moment the clearance was issued, and this strip is
		// about the same clearance at a later moment. Without moving it forward
		// the board would refuse the update as older work.
		issued = clearance.VoidAt
	}
	if issued.IsZero() {
		// A clearance stored before the strip existed. The fence needs a time
		// and this turn is the best one available; it is later than the
		// clearance, which is the safe direction.
		issued = input.Since()
	}
	return contract.Strip{
		FlightID: input.Flight.ID, Facility: input.Station.Facility,
		Callsign: input.Flight.Callsign, IFR: clearance.Rules == RulesIFR,
		DestinationICAO:      clearance.DestinationICAO,
		Destination:          clearance.Destination,
		VFR:                  string(clearance.VFR),
		Route:                clearance.Route,
		DepartureProcedure:   clearance.Departure,
		DepartureTransition:  clearance.DepartureTransition,
		AltitudeFt:           clearance.assigned(),
		CruiseAltitudeFt:     clearance.cruise(),
		ClimbVia:             clearance.ClimbVia,
		PublishedClimb:       clearance.PublishedClimb,
		DepartureFrequencyHz: clearance.DepartureFrequencyHz,
		SquawkCode:           clearance.Squawk,
		ClearanceID:          clearance.ID,
		IssuedBy:             input.Station.ID,
		IssuedAt:             issued,
		Amended:              clearance.Amended,
		ReadBack:             readBack,
		VoidAt:               clearance.VoidAt,
		Void:                 void || clearance.Void,
	}
}
