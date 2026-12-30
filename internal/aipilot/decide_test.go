package aipilot_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

const ground, tower contract.FrequencyHz = 121900000, 118800000

func menuOn(hz contract.FrequencyHz, revision uint64, items ...panel.PilotMenuItem) *panel.PilotMenu {
	return &panel.PilotMenu{FrequencyHz: hz, Role: contract.RoleGround, Revision: revision, Items: items}
}

var (
	readback = panel.PilotMenuItem{Key: "readback:abc", Label: "Read back", Sentence: "taxi to runway two five", Readback: true}
	taxi     = panel.PilotMenuItem{Key: "taxi_departure", Label: "Request taxi", Sentence: "request taxi", Expected: true}
	radio    = panel.PilotMenuItem{Key: "radio_check", Label: "Radio check", Sentence: "radio check"}
)

func TestTheExpectedCallIsPressed(t *testing.T) {
	action, ok := aipilot.Decide(aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, radio, taxi)})
	assert.True(t, ok)
	assert.Equal(t, aipilot.Press, action.Kind)
	assert.Equal(t, "taxi_departure", action.Item.Key)
	assert.Equal(t, contract.RoleGround, action.Role)
}

func TestAReadbackComesFirst(t *testing.T) {
	action, ok := aipilot.Decide(aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, taxi, readback), Contact: tower})
	assert.True(t, ok)
	assert.True(t, action.Readback)
	assert.Equal(t, "readback:abc", action.Item.Key)
}

func TestAFrequencyItWasToldToContactIsTunedAfterTheReadback(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, radio), Contact: tower}
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, aipilot.Action{Kind: aipilot.Tune, Frequency: tower}, action)

	_, ok = aipilot.Decide(aipilot.Mind{Tuned: tower, Contact: tower})
	assert.False(t, ok, "already there")
}

func TestNothingIsPressedTwiceOnOneMenu(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, taxi)}
	mind = mind.Pressing(aipilot.Action{})
	_, ok := aipilot.Decide(mind)
	assert.False(t, ok, "waiting for the answer")

	mind.Menu = menuOn(ground, 4, taxi)
	_, ok = aipilot.Decide(mind)
	assert.True(t, ok, "a newer menu is the answer")
}

func TestOnlyTheTunedPositionsMenuIsPressed(t *testing.T) {
	_, ok := aipilot.Decide(aipilot.Mind{Tuned: tower, Menu: menuOn(ground, 3, taxi)})
	assert.False(t, ok)
}

func TestNothingExpectedIsSilence(t *testing.T) {
	_, ok := aipilot.Decide(aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, radio)})
	assert.False(t, ok)
}

func TestAnExpectedChoiceIsItsFirstOption(t *testing.T) {
	choice := panel.PilotMenuItem{Key: "inbound_landing", Label: "Inbound", Expected: true, Options: []panel.PilotMenuItem{
		{Key: "inbound_landing:25", Label: "Runway 25", Sentence: "inbound runway two five"},
		{Key: "inbound_landing:07", Label: "Runway 07", Sentence: "inbound runway zero seven"},
	}}
	action, ok := aipilot.Decide(aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, choice)})
	assert.True(t, ok)
	assert.Equal(t, "inbound_landing:25", action.Item.Key)
}

func TestDelaysAreSeededAndBounded(t *testing.T) {
	assert.Equal(t, aipilot.Reaction("tx-1"), aipilot.Reaction("tx-1"))
	for _, id := range []string{"a", "b", "tx-1", "tx-2", "menu:7"} {
		r, d := aipilot.Reaction(id), aipilot.Dwell(id)
		assert.GreaterOrEqual(t, r, aipilot.ReactionMin)
		assert.Less(t, r, aipilot.ReactionMax)
		assert.GreaterOrEqual(t, d, aipilot.DwellMin)
		assert.Less(t, d, aipilot.DwellMax)
	}
	assert.GreaterOrEqual(t, aipilot.ReactionMin, 1500*time.Millisecond, "never sooner than the simulation's lead")
}

// Each position counts its own revisions: having pressed on Delivery's fifth
// menu says nothing about Ground's second.
func TestWaitingForAnAnswerIsPerPosition(t *testing.T) {
	mind := aipilot.Mind{Tuned: 119400000, Menu: &panel.PilotMenu{FrequencyHz: 119400000, Role: contract.RoleDelivery, Revision: 5,
		Items: []panel.PilotMenuItem{readback}}}
	mind = mind.Pressing(aipilot.Action{})
	mind.Tuned, mind.Menu = ground, menuOn(ground, 2, taxi)
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, "taxi_departure", action.Item.Key)
}

// A position that took a readback without a word and still offers it, on a
// newer menu, is not read back to again until it says something.
func TestAReadbackIsNotRepeatedIntoSilence(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, readback)}
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.True(t, action.Readback)
	mind = mind.Pressing(action)

	mind.Menu = menuOn(ground, 4, readback)
	_, ok = aipilot.Decide(mind)
	assert.False(t, ok, "nothing was said since the readback")
	item, held := aipilot.Unanswered(mind)
	assert.True(t, held)
	assert.Equal(t, readback.Key, item.Key)

	mind.Heard++
	action, ok = aipilot.Decide(mind)
	assert.True(t, ok, "the position spoke: say again, or the instruction again")
	assert.Equal(t, readback.Key, action.Item.Key)
	_, held = aipilot.Unanswered(mind)
	assert.False(t, held)
}

// Holding one readback back does not stop the pilot doing the rest.
func TestAReadbackHeldBackLeavesTheRest(t *testing.T) {
	other := panel.PilotMenuItem{Key: "readback:def", Label: "Read back", Sentence: "hold position", Readback: true}
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, readback)}
	action, _ := aipilot.Decide(mind)
	mind = mind.Pressing(action)

	mind.Menu = menuOn(ground, 4, readback, other, taxi)
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, "readback:def", action.Item.Key)

	mind.Menu = menuOn(ground, 4, readback, taxi)
	action, ok = aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, "taxi_departure", action.Item.Key)
}

func TestAPilotReportsASustainedTrafficStopOnGround(t *testing.T) {
	report := panel.PilotMenuItem{Key: "holding_for_traffic"}
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, report)}
	_, ok := aipilot.Decide(mind)
	assert.False(t, ok)
	mind.StoppedForTraffic = true
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, report.Key, action.Item.Key)
	mind = mind.Pressing(action)
	mind.Menu = menuOn(ground, 2, report)
	_, ok = aipilot.Decide(mind)
	assert.False(t, ok, "one report during the stop")
	mind.Menu = menuOn(ground, 3, report, readback)
	action, ok = aipilot.Decide(mind)
	assert.True(t, ok)
	assert.True(t, action.Readback)
}

// A pilot who cannot fly the approach says so in place of reading it back.
func TestAPilotSaysItIsUnableInPlaceOfTheReadback(t *testing.T) {
	unable := panel.PilotMenuItem{Key: "unable_approach"}
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, readback, unable)}
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	assert.True(t, action.Readback, "it can fly it")
	mind.UnableApproach = true
	action, ok = aipilot.Decide(mind)
	assert.True(t, ok)
	assert.Equal(t, unable.Key, action.Item.Key)
	assert.False(t, action.Readback)
	mind = mind.Pressing(action)
	_, ok = aipilot.Decide(mind)
	assert.False(t, ok, "once, and then it waits for the answer")
}
