package center

import (
	"context"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level, an arrival or a direct nothing says was heard or not.
//
// A call with no delivery result may be lost, or may still be in line, and this
// position is not told which. The line answers that: what is put in it after the
// call is reached after the call. So a reminder is put there that is out of date
// from the start, a marker. It is never said, and word that it was dropped is word
// that the call has had its turn. With no result after that the call is said
// again. That it was not heard is never assumed, so it is said again only while a
// pilot who has it, and one who has not, may both fly it: nothing newer has
// replaced it, and the traffic and the ground still allow it.

const (
	// resultLateAfter is when a delivery result has taken too long. A call whose
	// time was not recorded has its marker at the first look.
	resultLateAfter = 90 * time.Second
	// markerLostAfter is how long word of a marker is waited for. It is reached
	// only after everything ahead of it, so it is given longer than a reminder.
	markerLostAfter = 10 * time.Minute
)

// standing is what may be done now about a call not known to have been heard.
type standing int

const (
	standingHolds standing = iota
	// standingWaits is one traffic or the ground does not allow just now.
	standingWaits
	// standingOver is one a newer instruction, or the flight itself, has replaced.
	standingOver
)

// unheard is a call not known to have been heard.
type unheard struct {
	id        string
	at        time.Time
	words     contract.Words
	category  contract.TransmissionCategory
	elements  []contract.Element
	reminders uint8
}

// levelMissing is the readback clock of a level not known to have been heard.
func (m *Module) levelMissing(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, error) {
	level := *state.Assigned
	return resultMissing(rec, state, input, m.levelStands(ctx, state, input), unheard{
		id: level.ID, at: level.At, words: level.Words(), category: contract.CategoryInstruction,
		elements: level.elements(input), reminders: level.Reminders,
	})
}

// routeMissing is the same for an arrival or a direct.
func (m *Module) routeMissing(ctx context.Context, rec *recorder, state State, input contract.Input, cleared Instruction) (contract.Outcome, error) {
	elements := cleared.Elements
	if m.wouldTurnBack(ctx, input, elements) {
		elements = nil
	}
	return resultMissing(rec, state, input, m.routeStands(ctx, state, input, cleared), unheard{
		id: cleared.ID, at: cleared.At, words: cleared.Words(), category: contract.CategoryClearance,
		elements: elements, reminders: cleared.Reminders,
	})
}

func resultMissing(rec *recorder, state State, input contract.Input, stands standing, call unheard) (contract.Outcome, error) {
	now := input.Since()
	watching := readbacks.Arm(call.id, now)
	at := state.reminderAbout(call.id)
	switch {
	case now.Sub(call.at) < resultLateAfter:
		return rec.Silent("center_call_not_yet_heard", watching)
	case stands == standingOver:
		return rec.Silent("center_unheard_call_replaced")
	case input.PilotIsAnswering(input.Timer.ArmedAtTurn):
		return rec.Silent("center_pilot_is_already_answering", watching)
	case !input.OnFrequency():
		// They may never have been told, so they are when they are back.
		return rec.Silent("aircraft_not_addressable_on_center_frequency", watching)
	case at >= 0 && state.Reminding[at].inLine(now):
		return rec.Silent("center_reminder_waiting_for_the_channel", watching)
	case call.reminders >= maxReadbackReminders:
		return rec.Silent("center_readback_unacknowledged")
	}
	reminder := Reminder{ID: input.TransmissionID(), For: call.id, At: now, Since: now}
	words := verifyReadbackWords(input.Flight.Callsign, call.words)
	if at < 0 && call.reminders == 0 {
		// Not through speak: nothing is said, so there is nothing to say again to
		// a pilot who asks for the last call.
		reminder.Marker = true
		rec.Add(eventReminderDecided, reminder)
		marker := say(input, call.category, words)
		marker.StaleAt = now
		return rec.Transmit(marker, watching)
	}
	if stands == standingWaits {
		return rec.Silent("center_unheard_call_not_clear_now", watching)
	}
	if at >= 0 && state.Reminding[at].Unsaid {
		reminder.Since = state.Reminding[at].Since
	}
	rec.Add(eventReminderDecided, reminder)
	rec.Add(eventReadbackOverdue, readbackOverdue{ID: call.id})
	outcome, err := rec.instruct(input, call.category, words, call.elements, watching)
	if err != nil {
		return outcome, err
	}
	outcome.Transmission.StaleAt = now.Add(reminderStands)
	if reminder.Since.Before(now) {
		outcome.Transmission.OwedSince = reminder.Since
	}
	return outcome, nil
}

// levelStands reports whether a level may be given again.
func (m *Module) levelStands(ctx context.Context, state State, input contract.Input) standing {
	if state.DescendVia {
		return standingOver
	}
	if state.TerrainAlert != nil || state.holdsForTraffic(input.Since()) {
		return standingWaits
	}
	if clear, _ := m.clearLevel(ctx, state, input, state.Assigned.AltitudeFt); clear != state.Assigned.AltitudeFt {
		return standingWaits
	}
	return standingHolds
}

// routeStands reports whether an arrival or a direct may be given again. The
// newest change of route is the one the record before it is still kept for.
func (m *Module) routeStands(ctx context.Context, state State, input contract.Input, cleared Instruction) standing {
	via := slices.ContainsFunc(cleared.Elements, func(e contract.Element) bool { return e.Kind == contract.ElementDescendVia })
	withLevel := slices.ContainsFunc(cleared.Elements, func(e contract.Element) bool { return e.Altitude != nil })
	level := state.Assigned != nil && state.Assigned.ID == cleared.ID
	switch {
	case state.RouteBefore == nil || state.RouteBefore.ID != cleared.ID:
		return standingOver
	case state.Deviating || via && !state.DescendVia || withLevel && !level:
		return standingOver
	case state.OnVector != nil || state.TerrainAlert != nil || state.holdsForTraffic(input.Since()):
		return standingWaits
	}
	if fix := state.straightTo(cleared); fix != "" {
		if stands := m.directStands(ctx, state, input, fix, via, level); stands != standingHolds {
			return stands
		}
	}
	if via {
		if _, lost := m.conflict(ctx, input, state.DescendViaFt); lost || m.viaOverGround(ctx, state, input) {
			return standingWaits
		}
	}
	if level {
		return m.levelStands(ctx, state, input)
	}
	return standingHolds
}

// straightTo is the fix a clearance sends the aircraft straight to: a direct's, or
// the one an arrival it did not file is joined at.
func (s *State) straightTo(cleared Instruction) string {
	if s.DirectClearance != nil && s.DirectClearance.ID == cleared.ID {
		return s.Direct
	}
	if s.RouteBefore != nil && s.RouteBefore.ArrivalVia == s.ArrivalVia {
		// Joined already: this clearance changed something else about it.
		return ""
	}
	return s.ArrivalVia
}

// directStands reports whether the aircraft may still turn straight to a fix.
func (m *Module) directStands(ctx context.Context, state State, input contract.Input, fix string, via, level bool) standing {
	points, next, found := m.routeAhead(ctx, input)
	if !found {
		return standingWaits
	}
	at := slices.IndexFunc(points[min(next, len(points)):], func(p routePoint) bool { return p.ident == fix })
	if at < 0 {
		return standingOver
	}
	needed, clears := m.directOver(ctx, state, input, fix, via)
	if !clears || needed > 0 && (!level || state.Assigned.AltitudeFt < needed) {
		return standingWaits
	}
	if _, blocked := m.turnBackBlocked(ctx, state, input, points[next+at]); blocked {
		return standingWaits
	}
	return standingHolds
}

// wouldTurnBack reports a clearance onto an arrival whose first fixes are behind
// the aircraft. One it flies from its start would turn it around for them, so it
// is said again without the element.
func (m *Module) wouldTurnBack(ctx context.Context, input contract.Input, elements []contract.Element) bool {
	arrival := slices.ContainsFunc(elements, func(e contract.Element) bool {
		return e.Kind == contract.ElementClearedArrival || e.Kind == contract.ElementDescendVia
	})
	if !arrival {
		return false
	}
	points, next, found := m.routeAhead(ctx, input)
	return !found || slices.ContainsFunc(points[:min(next, len(points))], func(p routePoint) bool { return p.arrival })
}

// inLine reports a reminder nothing has been heard of yet.
func (r *Reminder) inLine(now time.Time) bool {
	if r.Marker {
		return !r.Unsaid && now.Sub(r.At) < markerLostAfter
	}
	return !r.Unsaid && now.Sub(r.At) < reminderLostAfter
}

// heard reports whether an instruction is known to have been heard.
func (s *State) heard(id string) bool {
	return s.Assigned != nil && s.Assigned.ID == id && s.Assigned.Heard ||
		s.ArrivalClearance != nil && s.ArrivalClearance.ID == id && s.ArrivalClearance.Heard ||
		s.DirectClearance != nil && s.DirectClearance.ID == id && s.DirectClearance.Heard
}

// saidAgain reports an instruction the pilot has, or may have from a second time
// it was said, whatever becomes of the first.
func (s *State) saidAgain(id string) bool {
	at := s.reminderAbout(id)
	return s.heard(id) || at >= 0 && !s.Reminding[at].Marker && !s.Reminding[at].Unsaid
}

// countReminder adds to the reminders given about an instruction, or takes one
// back that was never said. An arrival's or a direct's are counted only until it
// is known to have been heard.
func (s *State) countReminder(id string, by int) {
	count := func(reminders *uint8) { *reminders = uint8(max(0, int(*reminders)+by)) }
	if s.Assigned != nil && s.Assigned.ID == id {
		count(&s.Assigned.Reminders)
	}
	for _, cleared := range []*Instruction{s.ArrivalClearance, s.DirectClearance} {
		if cleared != nil && cleared.ID == id && !cleared.Heard {
			count(&cleared.Reminders)
		}
	}
}

// markerDone forgets the marker of an instruction that is known to have been
// heard.
func (s *State) markerDone(id string) {
	s.Reminding = slices.DeleteFunc(slices.Clone(s.Reminding), func(r Reminder) bool { return r.Marker && r.For == id })
}

// textOf is the words of an instruction still waiting to be read back.
func (s *State) textOf(id string) string {
	for _, cleared := range []*Instruction{s.ArrivalClearance, s.DirectClearance} {
		if cleared.awaited() == id {
			return cleared.Text
		}
	}
	if s.Assigned.awaited() == id {
		return s.Assigned.Text
	}
	return ""
}
