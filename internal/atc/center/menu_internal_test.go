package center

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The readback window opens on the delivery result, when the pilot has heard
// the words. Until then the menu offers no readback.

// An instruction counts as heard once it has played, or when the menu is
// holding no readback for it.
func TestAnInstructionIsHeardOnlyOnceTheCockpitPlayedIt(t *testing.T) {
	played := contract.Phrase{Text: "climb and maintain flight level three eight zero"}
	unplayed := contract.Phrase{Text: "cleared direct EASTB"}

	nothing := initialState()
	assert.True(t, owedHeard(nothing, played.Text), "nothing outstanding is heard")
	assert.True(t, owedHeard(nothing, "something else entirely"))

	assigned := State{Assigned: &Assignment{ID: "a", Phrase: played}}
	assert.False(t, owedHeard(assigned, played.Text), "the level has not been read back")
	assert.True(t, owedHeard(State{Assigned: &Assignment{ID: "a", Phrase: played, Heard: true}}, played.Text))

	// The text decides which instruction is meant, because a level and a direct
	// can be outstanding at once.
	both := State{
		Assigned:        &Assignment{ID: "a", Phrase: played, Heard: true},
		DirectClearance: &Instruction{ID: "d", Phrase: unplayed},
	}
	assert.True(t, owedHeard(both, played.Text), "the level has played even though the direct has not")
	assert.False(t, owedHeard(both, unplayed.Text), "and the direct has not")

	assert.False(t, owedHeard(State{ArrivalClearance: &Instruction{ID: "r", Phrase: unplayed}}, unplayed.Text))
}

// The levels offered are the filed level and the one set in the altitude
// window. A level within five hundred feet of the aircraft is not offered.
func TestTheLevelsOfferedAreTheOnesThePilotWouldAskFor(t *testing.T) {
	withPlan := &Module{plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
		return contract.FlightPlan{CruiseAltitudeFt: 38000}, true, nil
	})}
	input := contract.Input{World: contract.WorldView{Ownship: contract.AircraftState{
		Cockpit: &contract.Cockpit{SelectedAltitudeFt: new(24000.0)},
	}}}

	assert.Equal(t, []int{24000, 38000}, withPlan.wantedLevels(context.Background(), input, 13000))
	assert.Equal(t, []int{38000}, withPlan.wantedLevels(context.Background(), input, 24000),
		"the window is already set to where the aircraft is, so it is not a request")
	assert.Equal(t, []int{38000}, withPlan.wantedLevels(context.Background(), input, 23700),
		"three hundred feet is not a different level")

	// The window and the filed plan are each offered on their own.
	bare := contract.Input{World: contract.WorldView{Ownship: contract.AircraftState{}}}
	assert.Empty(t, (&Module{}).wantedLevels(context.Background(), bare, 13000),
		"nothing filed and no window set")
	assert.Equal(t, []int{24000}, (&Module{}).wantedLevels(context.Background(), input, 13000),
		"no filed plan, but a window set")
}

// A level is rounded to the hundred feet the window is set in. Zero, a negative
// or a non-finite value from the client is no level.
func TestALevelIsRoundedToTheHundredAndANonsenseIsNoLevel(t *testing.T) {
	for feet, want := range map[float64]int{
		0: 0, -1000: 0, 23949: 23900, 23950: 24000, 38000: 38000, 12345.6: 12300,
		math.NaN(): 0, math.Inf(1): 0, math.Inf(-1): 0,
	} {
		assert.Equal(t, want, contract.HundredsOfFeet(feet), "%v", feet)
	}
}
