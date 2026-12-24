package runtime

import (
	"testing"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func armed(input contract.Input, snapshot Snapshot) uint64 {
	outcome := contract.Outcome{Timers: []contract.TimerChange{{ID: "tx:readback", Kind: "center.readback_overdue"}}}
	stampTurn(input, snapshot, &outcome)
	return outcome.Timers[0].ArmedAtTurn
}

// Into Miami a readback reminder was re-armed in the second the pilot's
// readback was captured, stamped with a count that already included it, and
// fired again while that readback was still being checked. A turn the role has
// not finished is still the pilot answering, so the stamp is what the role has
// worked through.
func TestATimerIsStampedWithTheTurnsTheRoleHasWorkedThrough(t *testing.T) {
	reminder := contract.Input{Kind: contract.InputTimerFired, Flight: contract.FlightView{TurnsCaptured: 17}}
	if got := armed(reminder, Snapshot{WorkedThrough: 16}); got != 16 {
		t.Fatalf("re-armed with turn 17 in flight: stamped %d, want 16", got)
	}

	heard := contract.Input{Kind: contract.InputPilotTranscript, Flight: contract.FlightView{TurnsCaptured: 18},
		Transcript: &contract.Transcript{Ordinal: 17}}
	if got := armed(heard, Snapshot{WorkedThrough: 16}); got != 17 {
		t.Fatalf("set while working turn 17 with 18 captured: stamped %d, want 17", got)
	}

	stranger := contract.Input{Kind: contract.InputWorldChanged, Flight: contract.FlightView{TurnsCaptured: 9}}
	if got := armed(stranger, Snapshot{}); got != 9 {
		t.Fatalf("a role that never heard the pilot: stamped %d, want the captured 9", got)
	}
}

// The worked-through mark is stored with the commit, only ever moves forward,
// and moves for a turn that decided nothing too.
func TestTheWorkedThroughMarkOnlyMovesForward(t *testing.T) {
	store := NewMemoryStateStore()
	ref := StateRef{FlightID: "f", Role: contract.RoleCenter}
	commit := func(id string, expected, worked uint64, unchanged bool) {
		t.Helper()
		if _, err := store.Commit(t.Context(), CommitRequest{
			Ref: ref, EventID: id, Expected: expected, Body: []byte(`{}`),
			Unchanged: unchanged, WorkedThrough: worked,
		}); err != nil {
			t.Fatal(err)
		}
	}
	commit("a", 0, 5, false)
	commit("b", 1, 0, true)
	commit("c", 1, 3, true)
	snapshot, err := store.Load(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.WorkedThrough != 5 {
		t.Fatalf("worked through %d, want 5", snapshot.WorkedThrough)
	}
	commit("d", 1, 7, true)
	snapshot, _ = store.Load(t.Context(), ref)
	if snapshot.WorkedThrough != 7 {
		t.Fatalf("worked through %d, want 7 after a turn that decided nothing", snapshot.WorkedThrough)
	}
}
