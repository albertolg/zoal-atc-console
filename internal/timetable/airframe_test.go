package timetable_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// An aircraft's next flight is the first it took off on after it landed, by the address
// it broadcast, from whichever field, today or tomorrow.
func TestAnAircraftsNextFlight(t *testing.T) {
	flown := func(id int64, hex, origin, destination string, takeoffS int, recorded string) row {
		return row{id: id, callsign: "ACA1", hex: hex, origin: origin, destination: destination, takeoffS: takeoffS,
			durationS: 3600, recorded: recorded}
	}
	tt, err := timetable.Open(build(t, "2", []row{
		flown(1, "c0ffee", "CYYZ", "CYOW", 9*3600, "2026-11-24"),
		flown(2, "c0ffee", "CYOW", "CYUL", 8*3600, "2026-11-24"),
		flown(3, "c0f00d", "CYOW", "CYUL", 11*3600, "2026-11-24"),
		flown(4, "C0FFEE", "CYOW", "CYHZ", 12*3600, "2026-11-24"),
		flown(5, "c0ffee", "CYHZ", "CYOW", 15*3600, "2026-11-24"),
		flown(6, "c0ffee", "CYOW", "CYYZ", 6*3600, "2026-11-25"),
		flown(7, "", "CYYZ", "CYOW", 9*3600, "2026-11-24"),
	}))
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	tuesday := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	for _, c := range []struct {
		after  int64
		landed time.Duration
		next   int64
		leaves time.Duration
	}{
		{1, 10 * time.Hour, 4, 12 * time.Hour},
		{4, 13 * time.Hour, 5, 15 * time.Hour},
		{5, 16 * time.Hour, 6, 30 * time.Hour},
		{3, 12 * time.Hour, 0, 0},
		{7, 10 * time.Hour, 0, 0},
	} {
		f, found, err := tt.Flight(t.Context(), c.after)
		require.NoError(t, err)
		require.True(t, found)
		next, leaves, found, err := tt.NextFlight(t.Context(), f, tuesday.Add(c.landed))
		require.NoError(t, err)
		assert.Equal(t, c.next != 0, found, "after %d", c.after)
		assert.Equal(t, c.next, next.ID, "after %d", c.after)
		if found {
			assert.Equal(t, tuesday.Add(c.leaves), leaves)
		}
	}
	_, found, err := tt.Flight(t.Context(), 99)
	require.NoError(t, err)
	assert.False(t, found)
}

// An aircraft is known by its address, or failing that its registration, and one with
// neither is nobody's.
func TestAnAirframeIsNeverGuessed(t *testing.T) {
	assert.Equal(t, "hex:00ab12", (&timetable.Flight{ModeS: 0xab12, Registration: "C-FABC"}).Airframe())
	assert.Equal(t, "registration:C-FABC", (&timetable.Flight{Registration: "C-FABC"}).Airframe())
	assert.Empty(t, (&timetable.Flight{Callsign: "ACA1", ICAOType: "BCS3"}).Airframe())
}
