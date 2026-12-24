package flightreplay

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// flying is a flight that climbs out east along a latitude, one tick every five
// seconds: on the ground for a minute, then 200 knots and 2,000 feet a minute.
func flying(t *testing.T, id, callsign string, start time.Time) *Flight {
	t.Helper()
	var ticks []event.Envelope
	for i := 0; i <= 120; i++ {
		at := start.Add(time.Duration(i) * 5 * time.Second)
		airborneFor := at.Sub(start) - time.Minute
		longitude, altitude, ground, speed := -75.6+at.Sub(start).Hours()*15/(60*0.7), 400.0, true, 15.0
		if airborneFor > 0 {
			longitude = -75.6 + time.Minute.Hours()*15/(60*0.7) + airborneFor.Hours()*200/(60*0.7)
			altitude += airborneFor.Minutes() * 2000
			ground, speed = false, 200
		}
		body, err := json.Marshal(map[string]any{"state": map[string]any{
			"latitude_deg": 45.3, "longitude_deg": longitude,
			"altitude_ft_msl": altitude, "on_ground": ground, "groundspeed_kts": speed,
		}})
		require.NoError(t, err)
		ticks = append(ticks, event.Envelope{
			ID: fmt.Sprintf("%s-%d", id, i), OccurredAt: at, FlightID: id, Payload: body,
		})
	}
	return &Flight{Telemetry: ticks, Plan: &contract.FlightPlan{Callsign: callsign}}
}

// Two aircraft on one path two minutes apart are four miles and four thousand
// feet apart climbing out: separated, vertically.
func TestTwoMinutesInTrailIsSeparated(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	first := flying(t, "a", "AC21", start)
	second, err := first.Copy(CopyAs{Callsign: "AC22", FlightID: "b", ModeS: 2, Offset: 2 * time.Minute})
	require.NoError(t, err)

	measured := Measure([]*Flight{first, second})
	require.Len(t, measured.Closest, 1)
	assert.Empty(t, measured.Losses)
	assert.Equal(t, "AC21", measured.Closest[0].A)
	assert.Equal(t, "AC22", measured.Closest[0].B)
}

// Ten seconds in trail on one path is a loss: under a mile apart and a few
// hundred feet.
func TestTenSecondsInTrailIsALoss(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	first := flying(t, "a", "AC21", start)
	second, err := first.Copy(CopyAs{Callsign: "AC22", FlightID: "b", ModeS: 2, Offset: 10 * time.Second})
	require.NoError(t, err)

	measured := Measure([]*Flight{first, second})
	require.NotEmpty(t, measured.Losses)
	loss := measured.Losses[0]
	assert.Less(t, loss.ClosestNM, terminalMinimumNM)
	assert.Less(t, loss.VerticalFt, float64(verticalMinimumFt))
	assert.Equal(t, terminalMinimumNM, loss.MinimumNM)
	assert.Less(t, measured.Closest[0].GroundMeters, 1000.0, "and on the ground they were in a line")
}

// A paused simulator parks the aeroplane while the clock runs. Taken out, the
// flight is the same path on flight time, and a copy behind it stays behind it.
func TestAPauseIsTakenOutOfTheFlight(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	flight := flying(t, "a", "AC21", start)
	// Pause for ten minutes after the fourth airborne minute: the ticks before
	// stay, the ones after are the same positions ten minutes later.
	pausedAt := start.Add(5 * time.Minute)
	var ticks []event.Envelope
	for _, tick := range flight.Telemetry {
		if tick.OccurredAt.After(pausedAt) {
			tick.OccurredAt = tick.OccurredAt.Add(10 * time.Minute)
		}
		ticks = append(ticks, tick)
	}
	// The simulator's last report before it resumed: the same spot.
	var frozen event.Envelope
	for _, tick := range ticks {
		if !tick.OccurredAt.After(pausedAt) {
			frozen = tick
		}
	}
	frozen.ID += "-frozen"
	frozen.OccurredAt = pausedAt.Add(10 * time.Minute)
	var resumed []event.Envelope
	for _, tick := range ticks {
		resumed = append(resumed, tick)
		if tick.OccurredAt.Equal(pausedAt) {
			resumed = append(resumed, frozen)
		}
	}
	flight.Telemetry = resumed

	unpaused, pauses := flight.WithoutPauses()
	require.Len(t, pauses, 1)
	assert.Equal(t, pausedAt, pauses[0].From)
	last := unpaused.Telemetry[len(unpaused.Telemetry)-1].OccurredAt
	assert.Equal(t, start.Add(10*time.Minute), last, "the pause is gone from the clock")
	assert.Equal(t, pausedAt.Add(10*time.Minute), pauses[0].To)
}

// Two aircraft taxiing one behind the other closer than two wingspans is a
// ground conflict; ten seconds apart at fifteen knots is under eighty metres.
func TestTaxiingCloseBehindIsAGroundConflict(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	first := flying(t, "a", "AC21", start)
	second, err := first.Copy(CopyAs{Callsign: "AC22", FlightID: "b", ModeS: 2, Offset: 10 * time.Second})
	require.NoError(t, err)

	measured := Measure([]*Flight{first, second})
	require.NotEmpty(t, measured.GroundConflicts)
	assert.Less(t, measured.GroundConflicts[0].ClosestMeters, float64(groundConflictMeters))
}

// A copy standing where the original pushed back to, while the original taxis
// away from it, is not a ground conflict: every copy starts there, and nothing
// a controller says could have put it anywhere else.
func TestTheSharedGateIsNotAGroundConflict(t *testing.T) {
	start := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	first := flying(t, "a", "AC21", start)
	second, err := first.Copy(CopyAs{Callsign: "AC22", FlightID: "b", ModeS: 2, Offset: 10 * time.Second})
	require.NoError(t, err)

	measured := Measure([]*Flight{first, second})
	require.NotEmpty(t, measured.GroundConflicts, "past the apron, ten seconds behind is still close")
	firstFixes := fixes(first)
	apron := gateArea(firstFixes)
	for _, conflict := range measured.GroundConflicts {
		leader, ok := at(firstFixes, conflict.From)
		require.True(t, ok)
		follower, ok := at(fixes(second), conflict.From)
		require.True(t, ok)
		assert.False(t, apron(leader), "nothing counts on the apron")
		assert.False(t, apron(follower), "nothing counts on the apron")
	}
}
