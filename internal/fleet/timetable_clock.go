package fleet

import (
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// clock is the moment the timetable is read at: the wall clock, moved by
// shift. Its weekday chooses the recorded day that is flown.
func (s *spawner) clock(now time.Time) time.Time { return now.Add(s.shift) }

// timeOfDay is the time of day the timetable is read at.
func (s *spawner) timeOfDay(now time.Time) time.Duration {
	return timetable.TimeOfDay(s.clock(now))
}

// timetableShift is the shift that puts the timetable's clock at a time of day
// ("HH:MM", UTC) now, from where it runs on in real time. Empty is no shift.
func timetableShift(at string, now time.Time) (time.Duration, error) {
	at = strings.TrimSpace(at)
	if at == "" {
		return 0, nil
	}
	clock, err := time.Parse("15:04", at)
	if err != nil {
		return 0, fmt.Errorf("timetable-at %q: want HH:MM, UTC", at)
	}
	want := time.Duration(clock.Hour())*time.Hour + time.Duration(clock.Minute())*time.Minute
	return ((want-timetable.TimeOfDay(now))%timetable.Day + timetable.Day) % timetable.Day, nil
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
