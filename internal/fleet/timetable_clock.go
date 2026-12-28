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
