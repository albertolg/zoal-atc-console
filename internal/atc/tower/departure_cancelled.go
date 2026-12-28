package tower

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/readback"
)

// A departure cleared onto the runway that has stopped behind another aircraft.
//
// It cannot go, and nobody else gets the runway while it has it: neither the
// aircraft in front, which it is waiting for, nor anybody at another entry. The
// clearance is cancelled out loud (FAA JO 7110.65 3-9-11). The runway and the
// line-up spot go back when the pilot has heard that and is still stopped, and the
// aircraft is cleared again without calling when it is first in the line.

const (
	eventDepartureCancelled             = "tower.departure_cancelled"
	eventDepartureCancellationHeard     = "tower.departure_cancellation_heard"
	eventDepartureCancellationUnheard   = "tower.departure_cancellation_unheard"
	eventDepartureCancellationReadBack  = "tower.departure_cancellation_read_back"
	reasonDepartureCancelled            = "departure_cancelled"
	departureCancelledHold              = 2 * time.Minute
	reasonNoLineUpAfterCancelledTakeoff = "takeoff_cancelled"
)

// CancelledDeparture is a takeoff or line-up clearance this position took back.
type CancelledDeparture struct {
	Cancellation
	Kind ClearanceKind `json:"kind"`
	// HoldUntil is how long the runway is kept for telling the pilot.
	HoldUntil time.Time `json:"holdUntil"`
	// Returned is the runway given back.
	Returned bool `json:"returned,omitempty"`
	// Unresolved is a clearance taken back because nothing said whether it was
	// heard (result_overdue.go), not because of another aircraft.
	Unresolved bool `json:"unresolved,omitempty"`
	// DidNotGo is one taken back because the aircraft stood there, and OnRunway that
	// it stood on the runway when it was last told (departure_standing.go).
	DidNotGo bool `json:"didNotGo,omitempty"`
	OnRunway bool `json:"onRunway,omitempty"`
}

// awaited is its transmission while that still wants reading back.
func (c *CancelledDeparture) awaited() string {
	if c == nil || c.ReadBack {
		return ""
	}
	return c.ID
}

// departureCancelled is the cancellation as it was said, or is still to be.
type departureCancelled struct {
	Runway    string             `json:"runway"`
	Pavement  string             `json:"pavement"`
	HeldBy    string             `json:"heldBy,omitempty"`
	Cancelled CancelledDeparture `json:"cancelled"`
}

// cancelled is the clearance this position took back from a departure it still has.
func (h *HeldShort) cancelled() *CancelledDeparture {
	if h == nil {
		return nil
	}
	return h.Cancelled
}

// clearedBehind cancels the clearance of a departure that has stopped behind another
// aircraft. The second return is false for one with nothing in its way, and for one
// that has not heard its clearance: that one is not told twice at once.
func (m *Module) clearedBehind(ctx context.Context, rec *recorder, input contract.Input, surface contract.Surface, on pavement, clearance Clearance) (contract.Outcome, bool, error) {
	if !clearance.Heard {
		return contract.Outcome{}, false, nil
	}
	ahead, stuck := stuckBehind(surface, on, input)
	if !stuck {
		return contract.Outcome{}, false, nil
	}
	if clearance.Kind == ClearanceTakeoff {
		if _, taken, _ := m.take(ctx, input, on, purposeDeparture, departureHold); !taken {
			// The hold ran out between two reports, and the runway is somebody else's.
			rec.Add(eventRunwayReleased, runwayReleased{Pavement: on.name, Reason: "departure_hold_ran_out"})
		}
	}
	m.takeSpot(ctx, input, on.spoken)
	out, err := sayDepartureCancelled(rec, input, on.spoken, on.name, ahead.Callsign, CancelledDeparture{
		Kind: clearance.Kind, HoldUntil: input.Since().Add(departureCancelledHold),
	}, readbacks.Cancel(clearance.ID))
	return out, true, err
}

// sayDepartureCancelled tells the pilot, or records that they are still to be told.
func sayDepartureCancelled(rec *recorder, input contract.Input, runway, pavementName, heldBy string, cancelled CancelledDeparture, timers ...contract.TimerChange) (contract.Outcome, error) {
	takeoff, callsign := cancelled.Kind == ClearanceTakeoff, input.Flight.Callsign
	reason, elements := reasonTrafficDeparting, stopShort(runway)
	if cancelled.Unresolved {
		reason = nil
	}
	readBack, said := cancelDepartureWords(callsign, runway, takeoff, nil), cancelDepartureWords(callsign, runway, takeoff, reason)
	if cancelled.DidNotGo {
		if reason = nil; heldBy != "" {
			reason = reasonTrafficLanding
		}
		readBack, said = didNotGoWords(callsign, runway, cancelled.OnRunway, nil), didNotGoWords(callsign, runway, cancelled.OnRunway, reason)
		if cancelled.OnRunway {
			elements = leaveTheRunway(runway)
		}
	}
	cancelled.saidIn(input, readBack)
	rec.Add(eventDepartureCancelled, departureCancelled{
		Runway: runway, Pavement: pavementName, HeldBy: heldBy, Cancelled: cancelled,
	})
	if !input.OnFrequency() {
		return rec.Silent("aircraft_not_addressable_on_tower_frequency", timers...)
	}
	out, err := rec.instruct(input, contract.CategoryInstruction, said, elements, timers...)
	out = cancelled.limited(input, out)
	if cancelled.DidNotGo && out.Transmission != nil {
		out.Transmission.StaleAt = input.Since().Add(standingWordsStand)
	}
	return out, err
}

// departureTakenBack is a departure on the ground whose clearance was cancelled. The
// runway goes back once the pilot has heard that, or once the time kept for telling
// them has run out, and only with the aircraft stopped: one that is moving may have
// gone before it heard. The second return is false when nothing is left to do but
// work it as any other departure held short.
func (m *Module) departureTakenBack(ctx context.Context, input contract.Input, held HeldShort) (contract.Outcome, bool, error) {
	if held.Cancelled.DidNotGo {
		out, err := m.didNotGo(ctx, input, held)
		return out, true, err
	}
	rec, cancelled := &recorder{}, *held.Cancelled
	moving := input.World.Ownship.GroundspeedKts > stoppedKts
	if !cancelled.Returned {
		if moving {
			m.keepForCancelled(ctx, input, held)
			out, err := rec.Silent("tower_cancelled_departure_moving")
			return out, true, err
		}
		if cancelled.Heard || !input.Since().Before(cancelled.HoldUntil) {
			if !m.give(ctx, input, held.Pavement) {
				out, err := rec.Silent("tower_runway_release_failed")
				return out, true, err
			}
			rec.Add(eventRunwayReleased, runwayReleased{Pavement: held.Pavement, Reason: reasonDepartureCancelled})
			cancelled.Returned = true
		}
	}
	if !moving && input.OnFrequency() && cancelled.due(input.Since()) {
		out, err := sayDepartureCancelled(rec, input, held.Runway, held.Pavement, "", cancelled)
		return out, true, err
	}
	if held.Cancelled.Returned {
		return contract.Outcome{}, false, nil
	}
	out, err := rec.Silent("tower_departure_cancelled")
	return out, true, err
}

// keepForCancelled renews what this flight still has of the runway.
func (m *Module) keepForCancelled(ctx context.Context, input contract.Input, held HeldShort) {
	if held.Cancelled.Kind == ClearanceTakeoff {
		m.take(ctx, input, pavement{name: held.Pavement}, purposeDeparture, departureHold)
		if surface, issue := m.field(ctx, input); issue == "" {
			if on, resolved := runwayFor(surface, State{ExpectedRunway: held.Pavement}, held.Runway, ""); resolved {
				m.keepIntersections(ctx, input, surface, on, purposeDeparture)
			}
		}
	}
	m.takeSpot(ctx, input, held.Runway)
}

// keepPlace keeps the line-up spot for a departure that lost its takeoff clearance and
// is next to go. It is not told to line up, so everybody who can be would go in front of
// it. Like a line up, it does not keep the spot from an arrival that is near.
func (m *Module) keepPlace(ctx context.Context, input contract.Input, on pavement) {
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return
	}
	if _, _, inbound := arrivalToDepartureEnd(on, m.departingHere(ctx, surface, on, input), landingClearanceMeters); inbound {
		m.giveSpot(ctx, input, on.spoken)
		return
	}
	m.claimSpot(ctx, input, on.spoken, purposeLineUp, nextTurnHold)
}

// losePlace gives that spot back when the departure cannot be next: the one in front of
// it has to go first, and could not.
func (m *Module) losePlace(ctx context.Context, input contract.Input, held HeldShort, on pavement) {
	if held.cancelled() != nil {
		m.giveSpot(ctx, input, on.spoken)
	}
}

// departureCancellationReadback is the pilot saying the cancellation back.
func (m *Module) departureCancellationReadback(ctx context.Context, rec *recorder, held HeldShort, stateVersion uint64, input contract.Input) (contract.Outcome, error) {
	verdict, err := readback.Check(ctx, readback.Request{
		Model: m.model, Role: contract.RoleTower,
		Instruction:  readback.Instruction{Text: held.Cancelled.Text},
		Input:        input,
		StateVersion: stateVersion,
	})
	if err != nil {
		return contract.Outcome{}, err
	}
	switch verdict.Result {
	case readback.Correct:
		rec.Add(eventDepartureCancellationReadBack, transmissionConfirmed{ID: held.Cancelled.ID, ReadBack: true})
		return rec.Silent("tower_departure_cancellation_read_back")
	case readback.Incorrect:
		if held.Cancelled.DidNotGo && input.World.Ownship.GroundspeedKts >= rollingKts {
			// It is going, and nobody else has the runway.
			return rec.Silent("tower_cancelled_departure_rolling")
		}
		return sayDepartureCancelled(rec, input, held.Runway, held.Pavement, "", *held.Cancelled)
	default:
		return rec.speak(input, contract.CategorySayAgain, sayAgainWords(input.Flight.Callsign))
	}
}

// departureCancellationDelivered is what became of the cancellation on the radio. The
// second return is false for the result of any other transmission.
func departureCancellationDelivered(rec *recorder, state State, result contract.DeliveryResult) (contract.Outcome, bool, error) {
	cancelled := state.HeldShort.cancelled()
	if cancelled == nil || !cancelled.saidBy(result.TransmissionID) {
		return contract.Outcome{}, false, nil
	}
	// The runway goes back on the next report that shows the aircraft still
	// stopped, not here: it may have moved before it heard this.
	kind, reason := eventDepartureCancellationHeard, "tower_departure_cancellation_delivered"
	if !result.Delivered {
		kind, reason = eventDepartureCancellationUnheard, "tower_departure_cancellation_not_delivered"
	}
	rec.Add(kind, transmissionConfirmed{ID: result.TransmissionID})
	out, err := rec.Silent(reason)
	return out, true, err
}

// applyDepartureCancelled reduces this file's events. It reports false for any other.
func (s *State) applyDepartureCancelled(event contract.DomainEvent) (bool, error) {
	switch event.Kind {
	case eventDepartureCancelled:
		payload, err := contract.DecodeEvent[departureCancelled](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		// Back to a departure held short, which is worked without a call.
		s.Clearance, s.Standing = nil, nil
		s.HeldShort = &HeldShort{Runway: payload.Runway, Pavement: payload.Pavement, Cancelled: &payload.Cancelled}
	case eventDepartureCancellationHeard, eventDepartureCancellationUnheard, eventDepartureCancellationReadBack:
		payload, err := contract.DecodeEvent[transmissionConfirmed](contract.RoleTower, event)
		if err != nil {
			return true, err
		}
		if cancelled := s.HeldShort.cancelled(); cancelled != nil && cancelled.saidBy(payload.ID) {
			cancelled.result(payload.ID, event.Kind != eventDepartureCancellationUnheard)
			if event.Kind == eventDepartureCancellationReadBack {
				cancelled.ReadBack, s.HeldShort.ReadBack = true, true
			}
		}
	default:
		return false, nil
	}
	return true, nil
}

// heldShortAgain is a departure told to hold short. A cancellation it was given
// before stays on record, because the runway may still have to go back.
func (s *State) heldShortAgain(told departureHeldShort) {
	held := HeldShort{Runway: told.Runway, Pavement: told.Pavement}
	if cancelled := s.HeldShort.cancelled(); cancelled != nil && strings.EqualFold(s.HeldShort.Pavement, told.Pavement) {
		kept := *cancelled
		// Heard already, it is the hold short that wants reading back now.
		kept.ReadBack = kept.ReadBack || kept.Heard
		// It has called, and is owed the takeoff.
		kept.DidNotGo = false
		held.Cancelled = &kept
	}
	s.HeldShort = &held
}

// cancelDepartureWords takes back a takeoff or line-up clearance: "cancel takeoff
// clearance, hold position, hold short of runway two seven left, traffic departing"
// (FAA JO 7110.65 3-9-11 with the hold instructions of 3-7-2). There is no phrase for
// taking back "line up and wait", so that one is only told to hold.
func cancelDepartureWords(callsign, runway string, takeoff bool, reason contract.Words) contract.Words {
	hold := line("hold_position")
	if takeoff {
		hold = line("cancel_takeoff")
	}
	return address(callsign, then(joined(", ", hold, line("hold_short", "runway", spokenRunway(runway)), reason), "."))
}
