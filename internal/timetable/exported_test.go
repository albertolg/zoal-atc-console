package timetable_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// A timetable the research repository actually exported, read by this
// package. ZOAL_ATC_TIMETABLE names the file; without it the test is skipped,
// because the file is a hundred megabytes and is not checked in.
func TestAnExportedTimetableReads(t *testing.T) {
	path := os.Getenv("ZOAL_ATC_TIMETABLE")
	if path == "" {
		t.Skip("ZOAL_ATC_TIMETABLE is not set")
	}
	tt, err := timetable.Open(path)
	require.NoError(t, err)
	defer func() { _ = tt.Close() }()
	ctx := context.Background()
	meta := tt.Meta()
	assert.Equal(t, timetable.SchemaVersion, meta.Schema)
	assert.NotEmpty(t, meta.SourceDays)
	t.Logf("%d flights from %v, built %s", meta.Flights, meta.SourceDays, meta.BuiltAt)
	t.Logf("flown by weekday, Sunday first: %v", tt.Week())
	date := time.Now().UTC().Truncate(timetable.Day)

	cells := timetable.CellsWithin(45.32, -75.67, 30) // around CYOW
	busiest, most := time.Duration(0), 0
	for hour := time.Duration(0); hour < timetable.Day; hour += time.Hour {
		flying, err := tt.Airborne(ctx, date.Add(hour), cells)
		require.NoError(t, err)
		if len(flying) > most {
			busiest, most = hour, len(flying)
		}
	}
	t.Logf("busiest hour near Ottawa: %s UTC, %d airborne in its cells", busiest, most)
	require.NotZero(t, most)

	departing, err := tt.Departing(ctx, "CYOW", date, date.Add(timetable.Day))
	require.NoError(t, err)
	require.NotEmpty(t, departing)
	routed := 0
	for _, f := range departing {
		if f.Route != "" {
			routed++
		}
	}
	// Zero from an exporter run without navdata; the route itself is the
	// research repository's to test.
	t.Logf("%d of %d CYOW departures carry a route, e.g. %s %q", routed, len(departing),
		departing[0].Callsign, departing[0].Route)
	track, err := tt.Track(ctx, departing[0].ID)
	require.NoError(t, err)
	p, ok := track.At(departing[0].Duration / 2)
	require.True(t, ok)
	t.Logf("%s %s-%s at half way: %.3f %.3f alt %d", departing[0].Callsign, departing[0].Origin,
		departing[0].Destination, p.LatDeg, p.LonDeg, deref(p.AltFt))
}

func deref(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
