package tower

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A departure that has heard its takeoff clearance and does not go.
//
// Nobody else has the runway while it has it. So one that stands is asked, with the
// clearance said again, and one that goes on standing loses it out loud (FAA JO
// 7110.65 3-9-11). Whoever moves is told nothing: once the roll has begun a clearance
// is cancelled "only for the purpose of safety". Afterwards the pilot calls when
// ready. Told to exit and still on the runway, the aircraft keeps it, held as blocked.

const (
	// askAfter is how long a departure stands with its takeoff clearance before it is
	// asked. An aircraft in position is not left for "more than 90 seconds without
	// additional instructions" (3-9-4). Of 501 departures that went, in five recorded
	// flights, none stood longer than 24 seconds.
	askAfter = 90 * time.Second
	// goAfterAsked is how long it then has to go, from when it heard that, and once
	// more if its pilot has spoken by then.
	goAfterAsked = 90 * time.Second
	// standingWordsStand is how long either of the two may be said after it was
	// decided: one that has begun to roll meanwhile does not hear it.
	standingWordsStand = 10 * time.Second
	// othersGoFor is how long after that the others go first, while somebody still stands
	// beside its way out. It is not for ever: that one can be waiting for it to go.
	othersGoFor = 10 * time.Minute
	// besideTheWayMeters is how near its way out that is: half the wingspan of the one,
	// half the length of the other.
	besideTheWayMeters = 30.0
)

const (
	eventDepartureStanding = "tower.departure_standing"
	// purposeBlocked is the runway held for an aircraft standing on it that has no
	// clearance to be there.
	purposeBlocked = "blocked"
)

// Standing is a departure stopped with a takeoff clearance it has heard.
type Standing struct {
	// For is the clearance, and Since when the aircraft was first seen stopped with it.
	For   string    `json:"for"`
	Since time.Time `json:"since,omitzero"`
	// Asked is the transmission that asked it, until word of that comes, and OwedSince
	// when it was first to be asked: the place in line of one asked again.
	Asked     string    `json:"asked,omitempty"`
	OwedSince time.Time `json:"owedSince,omitzero"`
	// Until is when the clearance is taken back. Zero until it has been asked.
	Until time.Time `json:"until,omitzero"`
	// Turns is how often the pilot had spoken when Until was last set.
	Turns uint64 `json:"turns,omitempty"`
	// Longer is the pilot having been given longer for speaking, which is done once:
	// one who goes on speaking and does not go would keep the runway.
	Longer bool `json:"longer,omitempty"`
}

// takenBackAt is when the clearance is taken back, asked or not.
func (s *Standing) takenBackAt() time.Time {
	if s.Until.IsZero() {
		return s.Since.Add(askAfter + goAfterAsked)
	}
	return s.Until
}

// notRolling works a departure on the ground that has heard its takeoff clearance. The
// second return is false while there is nothing to say to it.
func (m *Module) notRolling(ctx context.Context, rec *recorder, state State, input contract.Input, surface contract.Surface, on pavement, meters float64) (contract.Outcome, bool, error) {
	clearance, now := *state.Clearance, input.Since()
	if !clearance.Heard {
		return contract.Outcome{}, false, nil
	}
	if input.World.Ownship.GroundspeedKts > stoppedKts {
		if state.Standing != nil {
			rec.Add(eventDepartureStanding, Standing{})
		}
		return contract.Outcome{}, false, nil
	}
	holder, taken, _ := m.take(ctx, input, on, purposeDeparture, departureHold)
	if !taken && holder.FlightID != "" {
		// The hold ran out while it moved, and the runway is somebody else's.
		return m.takeBackStanding(ctx, rec, input, on, clearance, meters, "")
	}
	m.keepTurn(ctx, input, on, clearance.Initial)
	if state.Standing == nil {
		rec.Add(eventDepartureStanding, Standing{For: clearance.ID, Since: now, Turns: input.Flight.TurnsCaptured})
		return contract.Outcome{}, false, nil
	}
	standing := *state.Standing
	if now.Before(standing.Since.Add(askAfter)) {
		return contract.Outcome{}, false, nil
	}
	if arriving, _, inbound := departureFinal(on, m.departingHere(ctx, surface, on, input)); inbound {
		return m.takeBackStanding(ctx, rec, input, on, clearance, meters, arriving.Callsign)
	}
	if arriving, beside := m.arrivalBeside(ctx, input, surface, on, 0); beside {
		return m.takeBackStanding(ctx, rec, input, on, clearance, meters, arriving.Callsign)
	}
	if !now.Before(standing.takenBackAt()) {
		if !standing.Longer && input.PilotIsAnswering(standing.Turns) {
			standing.Until, standing.Longer = now.Add(goAfterAsked), true
			rec.Add(eventDepartureStanding, standing)
			return contract.Outcome{}, false, nil
		}
		return m.takeBackStanding(ctx, rec, input, on, clearance, meters, "")
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if !standing.Until.IsZero() || !input.OnFrequency() || !m.takeoffStillPossible(ctx, surface, on, input, initial) {
		return contract.Outcome{}, false, nil
	}
	out, err := askStanding(rec, input, clearance, standing)
	return out, true, err
}

// askStanding says the clearance again and asks what the pilot means to do.
func askStanding(rec *recorder, input contract.Input, clearance Clearance, standing Standing) (contract.Outcome, error) {
	now := input.Since()
	if standing.OwedSince.IsZero() {
		standing.OwedSince = now
	}
	standing.Asked, standing.Turns = input.TransmissionID(), input.Flight.TurnsCaptured
	// Long enough for word of it, which sets the time that counts.
	standing.Until = now.Add(reminderLostAfter)
	rec.Add(eventDepartureStanding, standing)
	out, err := rec.instruct(input, contract.CategoryClearance, stillClearedWords(input.Flight.Callsign, clearance.Runway),
		[]contract.Element{contract.OnRunway(contract.ElementClearedTakeoff, clearance.Runway)})
	if out.Transmission != nil {
		out.Transmission.StaleAt, out.Transmission.OwedSince = now.Add(standingWordsStand), standing.OwedSince
	}
	return out, err
}

// standingAsked is word of that question. One dropped before it was said is asked
// again from its place in line. The second return is false for any other result.
func standingAsked(rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	result := *input.Delivery
	if state.Standing == nil || state.Standing.Asked == "" || state.Standing.Asked != result.TransmissionID {
		return contract.Outcome{}, false, nil
	}
	standing := *state.Standing
	standing.Asked, standing.Until = "", input.Since().Add(goAfterAsked)
	if !result.Delivered && result.Reason == contract.DeliveryStale {
		standing.Until = time.Time{}
	}
	rec.Add(eventDepartureStanding, standing)
	out, err := rec.Silent("tower_standing_departure_asked")
	return out, true, err
}

// takeBackStanding cancels the clearance. Where the aircraft is decides whether it is
// to stay short of the runway or leave it.
func (m *Module) takeBackStanding(ctx context.Context, rec *recorder, input contract.Input, on pavement, clearance Clearance, meters float64, arriving string) (contract.Outcome, bool, error) {
	m.takeSpot(ctx, input, on.spoken)
	out, err := sayDepartureCancelled(rec, input, on.spoken, on.name, arriving, CancelledDeparture{
		Kind: clearance.Kind, DidNotGo: true, OnRunway: meters <= onTheRunwayMeters,
	}, readbacks.Cancel(clearance.ID))
	return out, true, err
}

// didNotGo is a departure on the ground whose clearance was taken back because it did
// not go. It is not cleared again until its pilot calls. Before, it had heard that it
// was cleared, so the runway goes to nobody else until it has heard that it is not.
func (m *Module) didNotGo(ctx context.Context, input contract.Input, held HeldShort) (contract.Outcome, error) {
	rec, cancelled, now := &recorder{}, *held.Cancelled, input.Since()
	surface, on, meters, placed := m.placedAt(ctx, input, held)
	if !placed {
		return rec.Silent("tower_cancelled_departure_not_placed")
	}
	moving := input.World.Ownship.GroundspeedKts > stoppedKts
	if meters <= onTheRunwayMeters {
		if !cancelled.Returned {
			m.take(ctx, input, on, purposeBlocked, departureHold)
			m.takeSpot(ctx, input, on.spoken)
		}
		if cancelled.Heard {
			m.forget(ctx, input, recordDeparting, on.spoken)
			m.giveIntersections(ctx, input, surface, on)
		}
		if !moving && input.OnFrequency() && (cancelled.Failed || !now.Before(cancelled.SayAgainAt)) {
			// Heard or not: an aircraft standing there is told until it leaves.
			cancelled.OnRunway = true
			return sayDepartureCancelled(rec, input, held.Runway, held.Pavement, "", cancelled)
		}
		return rec.Silent("tower_runway_blocked_by_a_departure")
	}
	if !cancelled.Returned {
		gone := meters > heldShortMeters || (cancelled.OnRunway && meters > vacatedMeters)
		if !gone && (moving || !cancelled.Heard) {
			m.keepForCancelled(ctx, input, held)
		} else if m.give(ctx, input, held.Pavement) {
			rec.Add(eventRunwayReleased, runwayReleased{Pavement: held.Pavement, Reason: reasonDepartureCancelled})
		}
	}
	if !moving && input.OnFrequency() && cancelled.due(now) {
		cancelled.OnRunway = false
		return sayDepartureCancelled(rec, input, held.Runway, held.Pavement, "", cancelled)
	}
	return rec.Silent("tower_departure_calls_when_ready")
}

// placedAt is the runway a departure was held short of, and how far from it it is.
func (m *Module) placedAt(ctx context.Context, input contract.Input, held HeldShort) (contract.Surface, pavement, float64, bool) {
	surface, issue := m.field(ctx, input)
	if issue != "" {
		return surface, pavement{}, 0, false
	}
	on, resolved := runwayFor(surface, State{ExpectedRunway: held.Pavement}, held.Runway, "")
	if !resolved {
		return surface, on, 0, false
	}
	meters, measurable := metersFromRunway(on.runway, input.World.Ownship)
	return surface, on, meters, measurable
}

// readyOnTheRunway is the pilot of one still on the runway calling ready: cleared
// again, or told once more to leave. One short of the runway calls like any other
// departure, and the second return is false.
func (m *Module) readyOnTheRunway(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if cancelled := state.HeldShort.cancelled(); cancelled == nil || !cancelled.DidNotGo || !input.World.Ownship.OnGround {
		return contract.Outcome{}, false, nil
	}
	held := *state.HeldShort
	surface, on, meters, placed := m.placedAt(ctx, input, held)
	if !placed || meters > onTheRunwayMeters {
		return contract.Outcome{}, false, nil
	}
	initial, _ := m.divergingHeading(ctx, input, on)
	if m.takeoffStillPossible(ctx, surface, on, input, initial) {
		if _, taken, _ := m.takeForDeparture(ctx, input, surface, on, initial); taken {
			rec.Add(eventRunwayHeld, runwayHeld{Pavement: on.name, Purpose: purposeDeparture})
			out, err := m.clearForTakeoff(ctx, rec, state, input, on, initial)
			return out, true, err
		}
	}
	arriving, _, _ := departureFinal(on, m.departingHere(ctx, surface, on, input))
	held.Cancelled.OnRunway = true
	out, err := sayDepartureCancelled(rec, input, held.Runway, held.Pavement, arriving.Callsign, *held.Cancelled)
	return out, true, err
}

// callsWhenReady is a departure that lost its clearance by not going, and has heard so.
func (h *HeldShort) callsWhenReady() bool {
	cancelled := h.cancelled()
	return cancelled != nil && cancelled.DidNotGo && cancelled.Heard
}

// besideItsWayStill is an aircraft standing at another entry beside the way out of a
// departure that did not go when it was cleared. It may have been what stopped it, and
// cleared again at once it would keep the runway from the others for as long again.
func besideItsWayStill(surface contract.Surface, on pavement, held *HeldShort, input contract.Input) (contract.Track, bool) {
	cancelled := held.cancelled()
	if cancelled == nil || !cancelled.Heard || cancelled.Unresolved || cancelled.Kind != ClearanceTakeoff ||
		!samePavement(held.Pavement, on.name) || !input.Since().Before(cancelled.OwedSince.Add(othersGoFor)) {
		return contract.Track{}, false
	}
	ownship := input.World.Ownship
	line, found := entryOf(surface, on, ownship.Position())
	if !found {
		return contract.Track{}, false
	}
	for _, track := range input.World.Tracks {
		if standsAtAnotherEntry(surface, on, line, track) && nearTheWayOut(on, ownship, track.Position(), besideTheWayMeters) {
			return track, true
		}
	}
	return contract.Track{}, false
}

// applyStanding reduces this file's event. It reports false for any other.
func (s *State) applyStanding(event contract.DomainEvent) (bool, error) {
	if event.Kind != eventDepartureStanding {
		return false, nil
	}
	standing, err := contract.DecodeEvent[Standing](contract.RoleTower, event)
	s.Standing = nil
	if standing.For != "" {
		s.Standing = &standing
	}
	return true, err
}

// stillClearedWords asks a departure that has not gone. The clearance is in it because
// the pilot may think there is none.
func stillClearedWords(callsign, runway string) contract.Words {
	return address(callsign, line("still_cleared_for_takeoff", "runway", spokenRunway(runway)))
}

// didNotGoWords takes the clearance back: "cancel takeoff clearance, exit runway two
// seven left, advise when ready", or with the hold instructions of 3-7-2 short of it.
func didNotGoWords(callsign, runway string, onRunway bool, reason contract.Words) contract.Words {
	where := joined(", ", line("cancel_takeoff"), line("hold_short", "runway", spokenRunway(runway)))
	if onRunway {
		where = line("cancel_takeoff_exit", "runway", spokenRunway(runway))
	}
	return address(callsign, then(joined(", ", where, reason, line("advise_when_ready")), "."))
}

// leaveTheRunway is what that instructs an aircraft on the runway. "Hold position" is
// the takeoff cancelled, as in stopShort.
func leaveTheRunway(runway string) []contract.Element {
	return []contract.Element{contract.Actionless(contract.ElementHoldPosition), contract.OnRunway(contract.ElementVacate, runway)}
}
