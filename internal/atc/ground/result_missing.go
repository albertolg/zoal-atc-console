package ground

import (
	"context"
	"math"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A taxi nothing says was heard or not.
//
// A call with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So a reminder is put there that is out of date
// from the start, a marker. It is never said, and word that it was dropped is word
// that the call has had its turn. With no result after that the taxi is said
// again. That it was not heard is never assumed, so it is said again only where it
// takes nothing back from a pilot who is already taxiing on it.

const (
	// resultLateAfter is when a delivery result has taken too long.
	resultLateAfter = 90 * time.Second
	// markerLostAfter is how long word of a marker is waited for. It is reached
	// only after everything ahead of it, so it is given longer than a reminder.
	markerLostAfter = 10 * time.Minute
)

// resultMissing is the readback clock of a taxi not known to have been heard.
func (m *Module) resultMissing(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	instruction, now := *state.Taxi, input.Since()
	watching := readbackTimer(instruction.ID, now, instruction.Words())
	last := state.Reminding
	reminded := last != nil && last.For == instruction.ID
	switch {
	case state.HandedToTower || state.AwayAtTower != "":
		return rec.Silent("ground_handed_to_tower")
	case now.Sub(instruction.IssuedAt) < resultLateAfter:
		return rec.Silent("ground_instruction_not_yet_heard", watching)
	case !input.OnFrequency():
		// They may never have been told, so they are when they are back.
		return rec.Silent("aircraft_not_addressable_on_ground_frequency", watching)
	case state.reminderInLine(now) || state.markerInLine(now):
		return rec.Silent("ground_reminder_waiting_for_the_channel", watching)
	case instruction.Reminders >= maxReadbackReminders:
		return rec.Silent("ground_readback_unacknowledged")
	case !reminded && instruction.Reminders == 0:
		return mark(rec, input, instruction, watching)
	case state.stoppedSince():
		return rec.Silent("ground_unheard_taxi_waits_for_a_newer_stop", watching)
	}
	outcome, err := m.askAgain(rec, state, input)
	if err != nil {
		return outcome, err
	}
	if field, _ := m.field(ctx, input); field != nil && beforeTheStop(field, instruction, input.World.Ownship) {
		outcome.Transmission = contract.Instructing(outcome.Transmission, instruction.elementsAgain(state)...)
	}
	return outcome, nil
}

// mark puts a marker in line behind a taxi.
func mark(rec *recorder, input contract.Input, instruction TaxiInstruction, watching contract.TimerChange) (contract.Outcome, error) {
	now := input.Since()
	rec.Add(eventReminderDecided, Reminder{ID: input.TransmissionID(), For: instruction.ID, At: now, Since: now, Marker: true})
	outcome, err := rec.speak(input, contract.CategoryInstruction,
		verifyReadbackWords(input.Flight.Callsign, instruction.Words()), watching)
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now
	return outcome, nil
}

// markerInLine reports a marker behind the taxi that nothing has been heard of yet.
func (s *State) markerInLine(now time.Time) bool {
	last := s.Reminding
	return last != nil && last.Marker && s.Taxi != nil && last.For == s.Taxi.ID && !last.Unsaid && now.Sub(last.At) < markerLostAfter
}

// markerDone forgets the marker of a taxi that is known to have been heard.
func (s *State) markerDone(id string) {
	if last := s.Reminding; last != nil && last.Marker && last.For == id {
		s.Reminding = nil
	}
}

// saidAgain reports a taxi the pilot has, or may have from a second time it was
// said, whatever becomes of the first.
func (s *State) saidAgain(id string) bool {
	if s.Taxi == nil || s.Taxi.ID != id {
		return false
	}
	last := s.Reminding
	return s.Taxi.Heard || last != nil && last.For == id && !last.Marker && !last.Unsaid
}

// stoppedSince reports an aircraft told to stop, or being given to Tower, after
// its taxi: the taxi said again would send it on.
func (s *State) stoppedSince() bool {
	return s.SpacingHeld != "" || s.heldForTraffic() || s.RouteWatch.stopOutstanding() || !s.RouteWatch.HeldSince.IsZero() ||
		s.AlertedRunway != "" || s.OfferedToTower != "" || s.Emergency
}

// elementsAgain is the taxi's element for saying it again. One who has given way
// where it was told to, and been sent on, is not told to again.
func (i *TaxiInstruction) elementsAgain(state State) []contract.Element {
	elements := i.taxiElements()
	if state.ResumedMerge != nil && len(elements) > 0 {
		elements[0].GiveWayAt = nil
	}
	return elements
}

// beforeTheStop reports an aircraft on its route and short of the first place it
// was told to stop. Past there, the route given again would be joined beyond the
// hold line, and the hold short with it lost.
func beforeTheStop(field *diagram, instruction TaxiInstruction, ownship contract.AircraftState) bool {
	stop := len(instruction.Path) - 1
	if instruction.HoldLine != "" {
		stop = slices.Index(instruction.Path, instruction.HoldLine)
	}
	if stop < 0 {
		return false
	}
	position := ownship.Position()
	if line, found := field.nodes[instruction.Path[stop]]; !found || position.SurfaceMeters(line.Position()) <= arrivedMeters {
		return false
	}
	leg, nearest := -1, math.Inf(1)
	for i := 0; i+1 < len(instruction.Path); i++ {
		from, fromFound := field.nodes[instruction.Path[i]]
		to, toFound := field.nodes[instruction.Path[i+1]]
		if !fromFound || !toFound {
			continue
		}
		if meters := metersToSegment(ownship.LatitudeDeg, ownship.LongitudeDeg, from, to); meters < nearest {
			leg, nearest = i, meters
		}
	}
	return leg >= 0 && leg < stop && nearest <= locatedMeters
}
