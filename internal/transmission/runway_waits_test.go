package transmission_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// At a simulated Denver two runways stood empty for 9 minutes while "contact Tower"
// waited behind calls that could wait (#1777). It goes ahead of those of the last two
// minutes to the console's own aircraft, not of an older one, and not of a real pilot's.
func TestACallAnEmptyRunwayWaitsForGoesAheadOfNewerRoutineOnes(t *testing.T) {
	f := newFrequency(t)
	held, err := f.airtime.Claim(t.Context(), airtimeStation, "console-b", time.Minute)
	require.NoError(t, err)
	require.True(t, held)
	say := func(flight, words string, after time.Duration, runwayWaits bool) {
		f.decideFor(flight, words, f.now.Add(after), contract.Transmission{
			Category: contract.CategoryInstruction, Text: words, RunwayWaits: runwayWaits})
	}
	say("ai:1", "old", -150*time.Second, false)
	say("ai:2", "taxi", -30*time.Second, false)
	say("ai:3", "contact Tower", 0, true)
	say("another", "real taxi", time.Second, false)
	say("real", "real contact Tower", 2*time.Second, true)
	require.NoError(t, f.airtime.Yield(t.Context(), airtimeStation, "console-b"))
	say("ai:4", "last", 3*time.Second, false)

	assert.Equal(t, []string{"real taxi", "real contact Tower", "old", "contact Tower", "taxi", "last"}, f.aired())
}
