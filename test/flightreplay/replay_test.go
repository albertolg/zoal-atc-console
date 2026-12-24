//go:build flight

// A real journey, flown through this console again.
//
// It is a developer's instrument rather than a gate. It needs Redis, an X-Plane
// installation and the model, it takes minutes, and its answer can change when
// nothing in this repository did — the judge does not reproduce itself (D45).
// Failing a build on it would be failing a build on the weather.
//
// What it is for is the loop the hardening documents describe, without the
// flying: put the same flight in, read what a pilot would hear today,
// and write down what is still wrong. The transcript it prints is the artefact.
package flightreplay_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
	"github.com/x-z7a/zoal-atc-console/test/flightreplay"
	"github.com/x-z7a/zoal-atc-console/test/redistest"
)

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func TestFlyTheCapturedFlightAgain(t *testing.T) {
	// A capture is a directory of the streams one flight crossed, taken out of
	// the Redis it was flown on. None is kept in the repository: a recording is
	// evidence about the console as it was that day, and the console it was
	// evidence about moves on.
	fixture := os.Getenv("ZOAL_ATC_REPLAY_FLIGHT")
	if fixture == "" {
		t.Skip("ZOAL_ATC_REPLAY_FLIGHT names the captured flight to replay")
	}
	// Usually one. Aircraft the console flew that started in one second share a
	// recording, and are flown together, as they were.
	flights, err := flightreplay.LoadAll(fixture)
	require.NoError(t, err)

	xplane := os.Getenv("ZOAL_ATC_XPLANE")
	if xplane == "" {
		home, err := os.UserHomeDir()
		require.NoError(t, err)
		xplane = filepath.Join(home, "X-Plane 12")
	}
	if _, err := os.Stat(xplane); err != nil {
		t.Fatalf("this suite builds a dataset from a real installation:\n  %v\n\n"+
			"Point at one with ZOAL_ATC_XPLANE.", err)
	}

	// Long enough for a long flight. Forty-five minutes was the limit, and the
	// CYUL-KMIA journey — fifty-three transmissions over three hours flown —
	// took 44m10s on the first replay and ran past it on the second, which
	// threw the whole transcript away. ZOAL_ATC_REPLAY_TIMEOUT overrides it;
	// go test's own -timeout has to be at least as long.
	limit := 3 * time.Hour
	if value := strings.TrimSpace(os.Getenv("ZOAL_ATC_REPLAY_TIMEOUT")); value != "" {
		parsed, err := time.ParseDuration(value)
		require.NoError(t, err, "ZOAL_ATC_REPLAY_TIMEOUT is a Go duration, such as 90m")
		limit = parsed
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	// A named prefix survives the run, which is what makes a failure
	// inspectable: the streams and controller state are still there afterwards.
	// Unset, every run gets its own and cleans up after itself.
	prefix := os.Getenv("ZOAL_ATC_REPLAY_PREFIX")
	if prefix == "" {
		prefix = redistest.Prefix(t)
	}
	t.Logf("redis prefix %s", prefix)

	// The workers are quiet by default so the transcript is readable. When
	// something has gone wrong in the facility rather than in the flying, this
	// is how to hear about it.
	var workerLog *slog.Logger
	if level := os.Getenv("ZOAL_ATC_REPLAY_LOG"); level != "" {
		severity := slog.LevelInfo
		if strings.EqualFold(level, "debug") {
			severity = slog.LevelDebug
		}
		workerLog = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: severity}))
	}

	started := flights[0].Started()
	for _, flight := range flights {
		if at := flight.Started(); at.Before(started) {
			started = at
		}
	}
	console, err := flightreplay.Start(ctx, flightreplay.Config{
		Redis:   redistest.Addr(),
		Prefix:  prefix,
		XPlane:  xplane,
		LLM:     llmtest.Config(),
		Started: started,
		// ZOAL_ATC_REPLAY_POSITIONAL names the roles that keep memory per
		// position, so a role's switch-over can be flown before it is live.
		Positional: positionalRoles(t, os.Getenv("ZOAL_ATC_REPLAY_POSITIONAL")),
	}, workerLog)
	require.NoError(t, err)
	defer console.Close()

	reports, err := console.PlayAll(ctx, flights, flightreplay.Settle{})
	require.NoError(t, err)

	// A console that was not whole produces a transcript about nothing, so this
	// is checked before anything about the flying. It is the assertion that
	// would have caught the transmission worker returning at startup, which
	// took two runs and a Redis dig to find by hand.
	for _, failure := range console.Stopped() {
		t.Errorf("a component stopped before the flight ended: %s", failure.String())
	}

	for i, report := range reports {
		name := flights[i].FlightID()
		t.Logf("%s\n%s", name, transcript(report))
		t.Logf("%d turns in, %d transmissions out, %d acknowledged by the aircraft, "+
			"%s of wall clock, navdata %s",
			report.Turns, report.Spoken, report.Acknowledged,
			report.Took.Round(time.Second), report.Cycle)

		// Deliberately few otherwise, and none of them about wording. What has
		// to be true is that the facility worked the aeroplane at all: a replay
		// that answered nothing would pass quietly.
		assert.Equal(t, len(flights[i].Transcripts), report.Turns, "every transmission was put in")
		// Not asserted equal to Spoken. The pilot's radio is recorded, not
		// simulated: when the replay's controllers name a different frequency
		// than the one the pilot actually tuned on the day, the recorded
		// aircraft goes where it went, and a transmission for the frequency it
		// was never told about is correctly declined. So the gap is reported,
		// and it is where to look first — it marks the moment the replay
		// stopped being comparable.
		if report.Turns > 0 {
			assert.Greater(t, report.Spoken, 0, "somebody answered")
			assert.Greater(t, report.Acknowledged, 0, "the radio carried something")
		}
		for _, retune := range report.Retunes {
			t.Logf("retuned: recorded %.3f, replayed %.3f",
				float64(retune.Recorded)/1e6, float64(retune.Replayed)/1e6)
		}
		if declined := report.Spoken - report.Acknowledged; declined > 0 {
			t.Logf("%d transmissions declined: the recorded aircraft was not on the "+
				"frequency they were bound for", declined)
		}
	}
}

// transcript is the artefact: what a pilot would hear today, with where they
// were when they heard it.
func transcript(report *flightreplay.Report) string {
	var b strings.Builder
	b.WriteString("     time     where              who        said\n")
	for _, line := range report.Lines {
		where := "     on ground"
		if !line.OnGround {
			where = fmt.Sprintf("%10.0f ft", line.AltitudeFt)
		}
		mark := " "
		if !line.IsPilot && !line.Delivered {
			// The pilot never got this one.
			mark = "!"
		}
		fmt.Fprintf(&b, "%s %s %s %-10s %s\n",
			mark, line.At.Format("15:04:05"), where,
			strings.ToUpper(line.Speaker), line.Text)
	}
	return b.String()
}

func positionalRoles(t *testing.T, spec string) []contract.Role {
	t.Helper()
	var roles []contract.Role
	for _, value := range strings.Split(spec, ",") {
		if value = strings.TrimSpace(value); value == "" {
			continue
		}
		role := contract.Role(strings.ToLower(value))
		require.True(t, role.Valid(), "ZOAL_ATC_REPLAY_POSITIONAL names an unknown role %q", value)
		roles = append(roles, role)
	}
	return roles
}
