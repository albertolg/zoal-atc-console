package aipilot_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// ACA465 at Ottawa on 28 November: pushed back, and Ground's menu offered
// "Request taxi" without marking it expected, so the pilot had nothing to do
// and did nothing, for good, and nobody heard about it (#1218).
func TestAPilotOfferedNothingExpectedIsStalled(t *testing.T) {
	unexpectedTaxi := panel.PilotMenuItem{Key: "taxi_departure", Label: "Request taxi", Sentence: "request taxi"}
	stall, stalled := aipilot.Stalled(aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 4, unexpectedTaxi, radio)})
	assert.True(t, stalled)
	assert.Equal(t, aipilot.StallNoExpectedCall, stall)
}

func TestAPilotNobodyAnsweredIsStalled(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, radio, taxi)}
	action, ok := aipilot.Decide(mind)
	assert.True(t, ok)
	mind = mind.Pressing(action)
	stall, stalled := aipilot.Stalled(mind)
	assert.True(t, stalled, "pressed, and the position has published nothing newer")
	assert.Equal(t, aipilot.StallNoAnswer, stall)

	mind.Menu = menuOn(ground, 4, radio)
	stall, _ = aipilot.Stalled(mind)
	assert.Equal(t, aipilot.StallNoExpectedCall, stall, "answered, and now nothing is expected")
}

func TestAPilotWithSomethingToDoIsNotStalled(t *testing.T) {
	for name, mind := range map[string]aipilot.Mind{
		"an expected call":   {Tuned: ground, Menu: menuOn(ground, 3, radio, taxi)},
		"a readback owed":    {Tuned: ground, Menu: menuOn(ground, 3, readback)},
		"a channel to go to": {Tuned: ground, Menu: menuOn(ground, 3, radio), Contact: tower},
		"no menu yet":        {Tuned: ground},
		"another's menu":     {Tuned: tower, Menu: menuOn(ground, 3, radio)},
		"an empty menu":      {Tuned: ground, Menu: menuOn(ground, 3)},
	} {
		_, stalled := aipilot.Stalled(mind)
		assert.False(t, stalled, name)
	}
}
