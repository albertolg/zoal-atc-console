package transmission

import (
	"testing"
	"time"
)

func TestHopsSayWhereTheSecondsWent(t *testing.T) {
	input := time.Date(2026, 11, 19, 3, 7, 41, 0, time.UTC)
	timing := Timing{
		InputAt:     input,
		CommittedAt: input.Add(6467 * time.Millisecond),
		ReadAt:      input.Add(6480 * time.Millisecond),
	}
	queued := input.Add(6500 * time.Millisecond)
	heard := input.Add(13500 * time.Millisecond)

	got := attrs(timing.hops(queued, heard, 5*time.Second))
	want := map[string]int64{
		"decide_ms": 6467, "carry_ms": 13, "airtime_ms": 20, "deliver_ms": 7000,
		"playback_ms": 5000, "first_word_ms": 8500, "total_ms": 13500,
	}
	if len(got) != len(want) {
		t.Fatalf("hops = %v, want %v", got, want)
	}
	for name, ms := range want {
		if got[name] != ms {
			t.Fatalf("%s = %d, want %d (all: %v)", name, got[name], ms, got)
		}
	}
}

func TestHopsLeaveOutWhatNothingRecorded(t *testing.T) {
	input := time.Date(2026, 11, 19, 3, 7, 41, 0, time.UTC)
	// No commit stamp, as a hand-written entry ID gives none: the interval is
	// missing rather than reported as nothing.
	got := attrs((&Timing{InputAt: input, ReadAt: input.Add(time.Second)}).hops(input.Add(2*time.Second), time.Time{}, 0))
	if _, found := got["decide_ms"]; found {
		t.Fatalf("decide_ms reported without a commit: %v", got)
	}
	if got["airtime_ms"] != 1000 || got["since_input_ms"] != 2000 || len(got) != 2 {
		t.Fatalf("hops before the acknowledgement = %v", got)
	}
}

func attrs(pairs []any) map[string]int64 {
	out := map[string]int64{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i].(string)] = pairs[i+1].(int64)
	}
	return out
}
