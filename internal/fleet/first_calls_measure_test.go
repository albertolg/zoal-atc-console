package fleet

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// TestMeasureFirstCalls asks how many departures of a field make their first call
// in each minute after a pilot loads in there, with the overdue ones called at once
// as they were until 28 December 2026 and one at a time as they are now. It counts
// the timetable alone: no limit on the fleet, and a stand for everybody. A
// measurement, not a check.
//
//	ZOAL_ATC_MEASURE_CALLS=KDEN ZOAL_ATC_TIMETABLE=<file>
func TestMeasureFirstCalls(t *testing.T) {
	field := os.Getenv("ZOAL_ATC_MEASURE_CALLS")
	if field == "" {
		t.Skip("ZOAL_ATC_MEASURE_CALLS=<airport> measures the first calls after a pilot loads in there")
	}
	day, err := timetable.Open(os.Getenv("ZOAL_ATC_TIMETABLE"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = day.Close() })

	const watched = 60
	for hour := 14; hour <= 22; hour++ {
		began := time.Date(2026, 12, 9, hour, 0, 0, 0, time.UTC)
		for _, rule := range []struct {
			name             string
			latest, earliest time.Duration
			atOnce           bool
		}{{"before", 10 * time.Minute, 45 * time.Minute, true}, {"now", departLatest, departBefore, false}} {
			s := &spawner{}
			s.reset()
			boarded := map[int64]bool{}
			var minutes [watched]int
			overdue, last := 0, time.Duration(0)
			// Departures go on turning up all through the hour, as the spawner boards them.
			for at := began; at.Before(began.Add(watched * time.Minute)); at = at.Add(time.Minute) {
				leaving, err := day.Departing(t.Context(), field, at.Add(rule.latest), at.Add(rule.earliest))
				require.NoError(t, err)
				for _, f := range leaving {
					if boarded[f.ID] {
						continue
					}
					boarded[f.ID] = true
					calls, late := s.firstCall(field, f.Takeoff, at)
					if late {
						overdue++
						if rule.atOnce {
							calls = at
						}
						s.overdue[fmt.Sprint(f.ID)] = overdueCall{field: field, at: calls}
						last = max(last, calls.Sub(began))
					}
					if m := int(calls.Sub(began) / time.Minute); m < watched {
						minutes[m]++
					}
				}
			}
			sum := func(from, to int) (n int) {
				for _, c := range minutes[from:to] {
					n += c
				}
				return n
			}
			t.Logf("%s %02d:00Z %-6s: %2d overdue, the last calls at minute %2.0f; calls in minute 1: %2d, minutes 1-5: %2d, 6-10: %2d, 11-20: %2d, 21-40: %2d; busiest minute %d",
				field, hour, rule.name, overdue, last.Minutes(), minutes[0], sum(0, 5), sum(5, 10), sum(10, 20), sum(20, 40), slices.Max(minutes[:]))
		}
	}
}
