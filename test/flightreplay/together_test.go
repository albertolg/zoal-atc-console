//go:build flight

// Several real flights, flown by real pilots at the same time, put back through
// one console together.
//
// The convoy copies one flight; this plays recordings that were flown
// side by side, each with its own words, so what comes out is what the
// facility would now say to both of them — the party line, the separation, the
// handoffs — against what they actually did. The aircraft still fly their
// recordings whatever they are told: read the transcript next to the spacing.
package flightreplay_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
	"github.com/x-z7a/zoal-atc-console/test/flightreplay"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func TestFlyTogether(t *testing.T) {
	dirs := os.Getenv("ZOAL_ATC_REPLAY_FLIGHTS")
	if dirs == "" {
		t.Skip("ZOAL_ATC_REPLAY_FLIGHTS names the captured flights, comma separated, to fly together")
	}
	var cut time.Time
	if until := os.Getenv("ZOAL_ATC_REPLAY_UNTIL"); until != "" {
		parsed, err := time.Parse(time.RFC3339, until)
		require.NoError(t, err, "ZOAL_ATC_REPLAY_UNTIL is an RFC 3339 time")
		cut = parsed
	}
	var flights []*flightreplay.Flight
	var started time.Time
	for _, dir := range strings.Split(dirs, ",") {
		flight, err := flightreplay.Load(strings.TrimSpace(dir))
		require.NoError(t, err)
		if !cut.IsZero() {
			flight = flight.Until(cut)
		}
		flight, pauses := flight.WithoutPauses()
		for _, pause := range pauses {
			t.Logf("%s: simulator paused %s to %s, taken out", flight.Plan.Callsign,
				pause.From.Format("15:04:05"), pause.To.Format("15:04:05"))
		}
		if started.IsZero() || flight.Started().Before(started) {
			started = flight.Started()
		}
		flights = append(flights, flight)
	}

	xplane := os.Getenv("ZOAL_ATC_XPLANE")
	if xplane == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		xplane = filepath.Join(home, "X-Plane 12")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()
	prefix := os.Getenv("ZOAL_ATC_REPLAY_PREFIX")
	if prefix == "" {
		prefix = redistest.Prefix(t)
	}
	t.Logf("redis prefix %s", prefix)

	console, err := flightreplay.Start(ctx, flightreplay.Config{
		Redis: redistest.Addr(), Prefix: prefix, XPlane: xplane,
		LLM:     llmtest.Config(),
		Started: started,
	}, nil)
	require.NoError(t, err)
	defer console.Close()

	reports, err := console.PlayAll(ctx, flights, flightreplay.Settle{})
	require.NoError(t, err)
	for _, failure := range console.Stopped() {
		t.Errorf("a component stopped before the flights ended: %s", failure.String())
	}

	callsigns := make([]string, len(flights))
	for i, flight := range flights {
		callsigns[i] = flight.Plan.Callsign
	}
	t.Log("\n" + frequency(callsigns, reports))
	for i, report := range reports {
		t.Logf("%s: %d turns in, %d out, %d acknowledged", callsigns[i],
			report.Turns, report.Spoken, report.Acknowledged)
	}
	t.Log("\n" + runway(callsigns, reports))
	t.Log("\n" + spacing(flightreplay.Measure(flights), callsigns, reports))
}
