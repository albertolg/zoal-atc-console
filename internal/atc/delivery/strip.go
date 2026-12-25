package delivery

import (
	"context"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The public record of a clearance once the aircraft has it.
//
// Later positions work the aircraft from the strip: its code, level, procedure
// and route.
//
// The board is updated from the events the turn produced rather than from a
// call at each branch, so any path that withdraws a clearance also takes it off
// the board.

// board applies this turn's decisions to the public departure record.
//
// retired is a clearance belonging to a flight session that has just ended,
// which leaves the board as a cancelled one does.
//
// A store failure is recorded as an event and does not fail the turn, because
// the turn's reply to the pilot must still go out.
func (m *Module) board(ctx context.Context, state State, input contract.Input, retired *Clearance, outcome *contract.Outcome) error {
	if m.strips == nil && m.codes == nil {
		return nil
	}
	rec := &recorder{}
	if retired != nil {
		// The clearance and its code belonged to a flight that is over.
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
			// The aircraft has it, by delivery report or by readback. The two can
			// arrive in either order, so a delivery report must not clear an
			// earlier readback.
			m.post(ctx, rec, state, input, payload.ReadBack || state.Clearance.ReadBack, false)

		case eventClearanceVoid:
			payload, err := contract.DecodeEvent[clearanceVoid](contract.RoleDelivery, event)
			if err != nil {
				return err
			}
			if payload.Departed || state.Clearance == nil || state.Clearance.ID != payload.ID {
				continue
			}
			// A void clearance stays on the board: its route, level and code still
			// stand, and later positions need to see that it may not depart.
			m.post(ctx, rec, state, input, state.Clearance.ReadBack, true)

		case eventClearanceWithdrawn:
			payload, err := contract.DecodeEvent[clearanceWithdrawn](contract.RoleDelivery, event)
			if err != nil {
				return err
			}
			m.take(ctx, rec, input, payload.ID, payload.Reason)
			// The code goes back with the clearance. An amendment does not
			// withdraw the old clearance, so the aircraft keeps its code.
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

// giveBack returns a code to the pool and records it. If the pool refuses, the
// code stays reserved until its lease runs out, so the failure is recorded
// rather than retried.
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
		// A newer clearance is on the board, issued by another console.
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

// publicStrip is the clearance as later positions see it. It carries what the
// aircraft is cleared to do and leaves out how the clearance was negotiated.
func publicStrip(clearance Clearance, input contract.Input, readBack, void bool) contract.Strip {
	issued := clearance.IssuedAt
	if void {
		// The board fences updates by issue time. Voiding is a later update to
		// the same clearance, so the time has to move forward to be accepted.
		issued = clearance.VoidAt
	}
	if issued.IsZero() {
		// Older records have no issue time. This turn's time is later than the
		// clearance, so the update is accepted.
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
