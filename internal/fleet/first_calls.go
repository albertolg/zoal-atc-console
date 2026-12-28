package fleet

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// First calls (docs/architecture/traffic.md, "The bubble"): when a departure put
// at its stand calls for its clearance.
//
// One put there before its call time calls at that time. One put there after it
// is overdue. When a pilot loads in, a field's stands fill at once, and every
// departure of the next 25 minutes is overdue together. At a simulated Denver
// (kden/5, 28 December 2026) eighteen called in the first minute and asked Ground
// to push in the next four, and Ground's channel was 87 to 92% busy for ten
// minutes. So the overdue ones call one at a time, the earliest take-off first.
//
// overdueGap is the time between two of them, at one field. A departure took 46
// seconds of Ground's airtime at Denver, the mean of 91 in that flight: its push, its
// taxi and the readbacks of both. A ground channel worked well up to 54% busy
// (docs/architecture/traffic-flow.md, 4). The overdue ones get half of that, because
// the departures that are on time and the arrivals need the channel too: 46 seconds in
// every 170, rounded up to three minutes. Delivery reads a clearance out in 35
// seconds where it does not go by datalink, which is a fifth of its channel.
//
// The ones that are not overdue keep their own times and are not counted. Kept clear
// of those too, the last overdue departure at Denver would have called after an hour
// and three quarters.
const overdueGap = 3 * time.Minute

// overdueCall is the call given to an overdue departure: at which field, and when.
type overdueCall struct {
	field string
	at    time.Time
}

// firstCall is when a departure of field calls for its clearance, from what the
// timetable gives it, and whether it is overdue. The caller records an overdue one
// (s.overdue) once the aircraft is boarded.
func (s *spawner) firstCall(field string, takeoff time.Duration, now time.Time) (time.Time, bool) {
	at := callTime(takeoff, s.timeOfDay(now), now)
	if at.After(now) {
		return at, false
	}
	return s.nextOverdueCall(field, "", now), true
}

// nextOverdueCall is the earliest moment from a time on that is overdueGap from
// every overdue call at the field. A flight's own call is not in its own way.
func (s *spawner) nextOverdueCall(field, flightID string, from time.Time) time.Time {
	at := from
	for moved := true; moved; {
		moved = false
		for id, other := range s.overdue {
			if id != flightID && other.field == field && at.Sub(other.at).Abs() < overdueGap {
				at, moved = other.at.Add(overdueGap), true
			}
		}
	}
	return at
}

// forgetOldCalls drops the overdue calls too long past to be in the way of another.
func (s *spawner) forgetOldCalls(now time.Time) {
	for id, call := range s.overdue {
		if now.Sub(call.at) >= overdueGap {
			delete(s.overdue, id)
		}
	}
}

// callsResumed gives new calls to the aircraft whose time to call passed while
// nobody flew them. A console killed for some minutes leaves several, and they
// would all call the moment they are flown on. One that had called, or is still to
// call, keeps what it had.
//
// It is asked for one aircraft at a time, the earliest call first, once its newest
// save has been read.
func (s *spawner) callsResumed(flightID string, k *kept, savedAt, now time.Time) {
	if k.Mind == nil || k.Spawned == nil {
		return
	}
	due := k.Mind.ReadyAt
	if !due.After(savedAt) || due.After(now) {
		return
	}
	field := k.Spawned.Stand[0]
	k.Mind.ReadyAt = s.nextOverdueCall(field, flightID, now)
	k.Spawned.Overdue = k.Mind.ReadyAt
	s.overdue[flightID] = overdueCall{field: field, at: k.Mind.ReadyAt}
}

// callTime is when a departure taking off at a time of day calls for its
// clearance: off-block (take-off less taxiOut) less callBefore, the nearest
// such moment to now, which is now itself when it has passed. tod is the
// timetable's time of day at now.
func callTime(takeoff, tod time.Duration, now time.Time) time.Time {
	until := ((takeoff-taxiOut-callBefore-tod)%timetable.Day + timetable.Day) % timetable.Day
	if until > timetable.Day/2 {
		return now // already past
	}
	return now.Add(until)
}
