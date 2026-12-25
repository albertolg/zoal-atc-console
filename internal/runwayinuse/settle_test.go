package runwayinuse

import (
	"strings"
	"testing"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

var flowRunways = []contract.Runway{{Ends: []contract.RunwayEnd{{Ident: "07"}, {Ident: "25"}}}}

func windAt(minute int, from, speed int) contract.Observation {
	return contract.Observation{
		Station:    "CYOW",
		ObservedAt: time.Date(2026, 11, 29, 14, minute, 0, 0, time.UTC),
		Wind:       contract.Wind{DirectionDeg: from, SpeedKts: speed},
	}
}

func settle(t *testing.T, current Decision, held bool, observation contract.Observation) (Decision, bool, *Changeover) {
	t.Helper()
	fresh, chosen := Select(observation, true, nil, flowRunways, nil)
	return Settle(current, held, fresh, chosen, observation, true, nil, flowRunways)
}

// The first observation decides; there is nothing to turn from.
func TestSettleTakesTheFirstChoice(t *testing.T) {
	decision, write, change := settle(t, Decision{}, false, windAt(0, 250, 10))
	if !write || change != nil || decision.Ident != "25" {
		t.Fatalf("first decision = %+v write=%v change=%v; want 25, written, no change", decision, write, change)
	}
}

// One report leaning the other way is a candidate, not a turn; the second in
// a row turns the field.
func TestSettleTurnsOnTheSecondReportInARow(t *testing.T) {
	decision, _, _ := settle(t, Decision{}, false, windAt(0, 200, 8))
	if decision.Ident != "25" {
		t.Fatalf("decided %s, want 25", decision.Ident)
	}
	// 160 at 8 is a 1.4 kt tailwind on 25: it favours 07 and is not enough
	// behind 25 to turn the field at once.
	decision, write, change := settle(t, decision, true, windAt(30, 160, 8))
	if !write || change != nil || decision.Ident != "25" {
		t.Fatalf("after one report for 07: %+v change=%v; want still 25", decision, change)
	}
	if decision.Candidate == nil || decision.Candidate.Ident != "07" || decision.Confirmed != 1 {
		t.Fatalf("candidate = %+v (%d); want 07 once", decision.Candidate, decision.Confirmed)
	}
	decision, _, change = settle(t, decision, true, windAt(59, 160, 8))
	if change == nil || change.From.Ident != "25" || change.To.Ident != "07" || decision.Ident != "07" {
		t.Fatalf("after two reports for 07: %+v change=%+v; want turned 25 -> 07", decision, change)
	}
	if decision.Candidate != nil || !decision.Since.Equal(windAt(59, 0, 0).ObservedAt) {
		t.Fatalf("turned decision kept a candidate or the wrong time: %+v", decision)
	}
}

// A wind that swings back before it is confirmed leaves the field where it
// was and forgets the candidate.
func TestSettleForgetsACandidateTheWindLeft(t *testing.T) {
	decision, _, _ := settle(t, Decision{}, false, windAt(0, 230, 6))
	decision, _, _ = settle(t, decision, true, windAt(20, 50, 4))
	decision, _, change := settle(t, decision, true, windAt(40, 240, 7))
	if change != nil || decision.Ident != "25" || decision.Candidate != nil || decision.Confirmed != 0 {
		t.Fatalf("after a swing back: %+v change=%v; want 25 with no candidate", decision, change)
	}
	decision, _, change = settle(t, decision, true, windAt(59, 50, 4))
	if change != nil {
		t.Fatalf("a single report after the swing back turned the field: %+v", change)
	}
}

// Past five knots of tailwind on the runway in use the field turns at once.
func TestSettleTurnsAtOnceForATailwind(t *testing.T) {
	decision, _, _ := settle(t, Decision{}, false, windAt(0, 250, 10))
	decision, _, change := settle(t, decision, true, windAt(30, 70, 12))
	if change == nil || decision.Ident != "07" {
		t.Fatalf("12 kt behind 25: %+v change=%v; want an immediate turn to 07", decision, change)
	}
	if !strings.Contains(change.To.Reason, "tailwind on 25") {
		t.Fatalf("reason %q does not say why it turned at once", change.To.Reason)
	}
}

// An observation already weighed, or one that chooses nothing, changes
// nothing about the runway.
func TestSettleIgnoresWhatItHasSeenAndWhatChoosesNothing(t *testing.T) {
	decision, _, _ := settle(t, Decision{}, false, windAt(10, 250, 10))
	if _, write, _ := settle(t, decision, true, windAt(10, 70, 12)); write {
		t.Fatal("an observation no newer than the decision was weighed again")
	}
	calm := windAt(30, 0, 0)
	calm.Wind = contract.Wind{}
	next, write, change := Settle(decision, true, Choice{}, false, calm, true, nil, flowRunways)
	if !write || change != nil || next.Ident != "25" || !next.BasedOn.Equal(calm.ObservedAt) {
		t.Fatalf("an observation choosing nothing: %+v write=%v change=%v", next, write, change)
	}
	if _, write, _ := Settle(decision, true, Choice{}, false, contract.Observation{}, false, nil, flowRunways); write {
		t.Fatal("no observation at all was recorded as weighed")
	}
}

// A decision for a runway the field no longer has is no decision.
func TestSettleStartsAgainWhenTheRunwayIsGone(t *testing.T) {
	stale := Decision{Ident: "36", BasedOn: windAt(50, 0, 0).ObservedAt}
	decision, write, change := settle(t, stale, true, windAt(0, 250, 10))
	if !write || change != nil || decision.Ident != "25" {
		t.Fatalf("decision over a vanished runway: %+v write=%v change=%v", decision, write, change)
	}
}
