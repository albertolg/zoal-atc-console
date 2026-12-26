package approach

import (
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// tenMilesOut is UAL1857 at O'Hare, cleared and established on 28C's final, sent to
// Tower.
func tenMilesOut(t *testing.T, change func(*State)) *contract.Transmission {
	t.Helper()
	state := onItsBaseTo28C(clearedAt)
	state.Vectoring, state.Assigned = nil, nil
	state.Approach = &Clearance{ID: "clearance", Kind: "ils", Ident: "I28C", Runway: "28C", Heard: true, ReadBack: true}
	change(&state)
	said, state := arrivalTo28C(t, state, clearedAt, on28CsFinal(9.9), nil)
	require.NotNil(t, said)
	require.Contains(t, said.Text, "contact Tower")
	require.Equal(t, string(contract.RoleTower), state.HandedTo)
	return said
}

// UAL1857 was sent to Tower ten miles out, behind three minutes of headings and levels.
// It heard it on the runway's edge, and went around for want of a landing clearance.
func TestContactTowerGoesAheadOfTheRoutineCallsWaiting(t *testing.T) {
	tower := tenMilesOut(t, func(*State) {})
	assert.True(t, tower.StaleAt.IsZero(), "it is said however late")
	assert.False(t, tower.Separates, "an instruction for separation still goes first")

	turn, _ := skw5674(t, onItsBaseTo28C(clearedAt.Add(-20*time.Second)), clearedAt.Add(-20*time.Second))
	line := []struct {
		what  string
		since time.Time
	}{
		{"a heading", clearedAt.Add(-80 * time.Second)}, {"a level", clearedAt.Add(-40 * time.Second)},
		{"a turn onto final", turn.OwedSince}, {"Tower", tower.OwedSince},
		{"a heading that has waited longer", clearedAt.Add(-100 * time.Second)},
	}
	sort.SliceStable(line, func(i, j int) bool { return line[i].since.Before(line[j].since) })
	var said []string
	for _, call := range line {
		said = append(said, call.what)
	}
	assert.Equal(t, []string{"a turn onto final", "a heading that has waited longer", "Tower", "a heading", "a level"}, said)
}

// On Tower's frequency it would never hear what Approach told it before.
func TestContactTowerIsSaidAfterWhatTheAircraftWasTold(t *testing.T) {
	told := radarDecision{ID: "level", At: clearedAt.Add(-50 * time.Second), Since: clearedAt.Add(-50 * time.Second), Instructs: true}
	for name, change := range map[string]func(*State){
		"a level not yet heard":   func(s *State) { s.Unheard = []radarDecision{told} },
		"an answer not yet heard": func(s *State) { s.Answered = &told },
		"a call after it as well": func(s *State) {
			s.Unheard = []radarDecision{told, {ID: "call", At: clearedAt.Add(-5 * time.Second), Since: clearedAt.Add(-5 * time.Second), Calls: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			tower := tenMilesOut(t, change)
			assert.Equal(t, told.Since.Add(time.Millisecond), tower.OwedSince)
		})
	}
	longAgo := tenMilesOut(t, func(s *State) {
		s.Unheard = []radarDecision{{ID: "level", At: clearedAt.Add(-3 * time.Minute), Since: clearedAt.Add(-3 * time.Minute), Instructs: true}}
	})
	assert.Equal(t, clearedAt.Add(-contactAhead), longAgo.OwedSince)
}
