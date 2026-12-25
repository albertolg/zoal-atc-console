package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level assignment is shared because the radar picture cannot show it: an
// aircraft cleared to FL400 and climbing through FL360 shows FL360, and the
// controller of the one behind it needs to know FL400 is taken (FAA JO 7110.65
// 4-5-1, 5-5-4). A record that is incomplete or never expires would block a
// level for good.
func TestALevelIsRefusedUnlessItCouldBeGivenBack(t *testing.T) {
	assigned := time.Date(2026, 10, 7, 14, 2, 0, 0, time.UTC)

	whole := func() *contract.LevelAssignment {
		level := &contract.LevelAssignment{
			FlightID:   "cyyz-ac21",
			AltitudeFt: 40_000,
			Role:       contract.RoleCenter,
			Station:    "CYYZ_C",
			At:         assigned,
			Until:      assigned.Add(10 * time.Minute),
		}
		return level
	}

	assert.NoError(t, whole().Validate())

	for _, test := range []struct {
		name   string
		break_ func(level *contract.LevelAssignment)
		want   string
	}{
		{
			name:   "no flight",
			break_: func(level *contract.LevelAssignment) { level.FlightID = "  " },
			want:   "atc contract: level assignment needs a flight",
		}, {
			name:   "no altitude",
			break_: func(level *contract.LevelAssignment) { level.AltitudeFt = 0 },
			want:   "atc contract: level assignment needs an altitude, got 0",
		}, {
			// The refused number is in the message.
			name:   "an altitude that is not one",
			break_: func(level *contract.LevelAssignment) { level.AltitudeFt = -1 },
			want:   "atc contract: level assignment needs an altitude, got -1",
		}, {
			name:   "no time it was assigned",
			break_: func(level *contract.LevelAssignment) { level.At = time.Time{} },
			want:   "atc contract: level assignment needs a time and an expiry after it",
		}, {
			// The record would lapse before anything could read it.
			name:   "an expiry at the same instant",
			break_: func(level *contract.LevelAssignment) { level.Until = assigned },
			want:   "atc contract: level assignment needs a time and an expiry after it",
		}, {
			// An expiry has to follow the assignment.
			name:   "an expiry before the assignment",
			break_: func(level *contract.LevelAssignment) { level.Until = assigned.Add(-time.Minute) },
			want:   "atc contract: level assignment needs a time and an expiry after it",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			level := whole()
			test.break_(level)
			assert.EqualError(t, level.Validate(), test.want)
		})
	}
}
