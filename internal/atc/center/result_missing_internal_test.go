package center

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An arrival said again must not undo what the aircraft was told after it.
func TestAnArrivalIsNotSaidAgainOverANewerInstruction(t *testing.T) {
	m := New(Dependencies{})
	arrival := Instruction{ID: "arrival", Elements: descendViaElements("CANUC7", "08R")}
	given := State{DescendVia: true, ArrivalClearance: &arrival, RouteBefore: &routeBefore{ID: "arrival"}}
	assert.Equal(t, standingHolds, m.routeStands(t.Context(), given, contract.Input{}, arrival))

	for name, change := range map[string]func(*State){
		"a level instead of its altitudes": func(s *State) {
			s.DescendVia, s.ViaSuspended, s.Assigned = false, true, &Assignment{ID: "level", AltitudeFt: 24000}
		},
		"another route":            func(s *State) { s.RouteBefore = &routeBefore{ID: "direct"} },
		"another route, confirmed": func(s *State) { s.RouteBefore = nil },
		"a deviation":              func(s *State) { s.Deviating = true },
	} {
		newer := given
		change(&newer)
		assert.Equal(t, standingOver, m.routeStands(t.Context(), newer, contract.Input{}, arrival), name)
	}
	turned := given
	turned.OnVector = &OnVector{HeadingDeg: 270}
	assert.Equal(t, standingWaits, m.routeStands(t.Context(), turned, contract.Input{}, arrival), "on a heading")
}
