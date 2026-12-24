package aipilot_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

var pressedAt = time.Date(2026, 12, 1, 0, 5, 12, 0, time.UTC)

// calledOnce is a pilot that asked for taxi and has heard nothing since.
func calledOnce(t *testing.T) aipilot.Mind {
	t.Helper()
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, taxi)}
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	mind = mind.Pressing(action)
	mind.PressedAt = pressedAt
	_, ok = aipilot.Decide(mind)
	require.False(t, ok, "waiting for the answer")
	return mind
}

// A call nobody answered is made again, as a crew does after a minute or two
// of silence: the controller missed it or forgot it. AAL2438 sat at San
// Diego's gate; a pilot whose call went unanswered waited for good.
func TestAnUnansweredCallIsMadeAgain(t *testing.T) {
	mind := calledOnce(t)
	_, again := aipilot.Repeat(mind, pressedAt.Add(aipilot.RepeatMin-time.Second))
	assert.False(t, again, "not before the shortest wait")

	mind, again = aipilot.Repeat(mind, pressedAt.Add(aipilot.RepeatMax))
	require.True(t, again)
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	assert.Equal(t, taxi.Key, action.Item.Key, "the same call")
}

// Anything said to the pilot since is an answer, "stand by" included.
func TestACallAnsweredIsNotMadeAgain(t *testing.T) {
	mind := calledOnce(t)
	mind.Heard++
	_, again := aipilot.Repeat(mind, pressedAt.Add(time.Hour))
	assert.False(t, again)
}

// A newer menu from the position is its answer, and the pilot decides on it.
func TestANewerMenuIsAnAnswer(t *testing.T) {
	mind := calledOnce(t)
	mind.Menu = menuOn(ground, 4, taxi)
	_, again := aipilot.Repeat(mind, pressedAt.Add(time.Hour))
	assert.False(t, again)
}

// A pilot calls again a few times and then stops and waits, reporting the
// stall, rather than calling into silence for ever.
func TestACallIsMadeAgainAFewTimes(t *testing.T) {
	mind := calledOnce(t)
	at := pressedAt
	for i := range aipilot.MaxRepeats {
		at = at.Add(aipilot.RepeatMax)
		var again bool
		mind, again = aipilot.Repeat(mind, at)
		require.True(t, again, "repeat %d", i+1)
		action, ok := aipilot.Decide(mind)
		require.True(t, ok)
		mind = mind.Pressing(action)
		mind.PressedAt = at
	}
	_, again := aipilot.Repeat(mind, at.Add(time.Hour))
	assert.False(t, again)
	stall, stalled := aipilot.Stalled(mind)
	assert.True(t, stalled)
	assert.Equal(t, aipilot.StallNoAnswer, stall)
}

// A new call starts the count again.
func TestANewCallStartsTheCountAgain(t *testing.T) {
	mind := calledOnce(t)
	mind, _ = aipilot.Repeat(mind, pressedAt.Add(aipilot.RepeatMax))
	action, _ := aipilot.Decide(mind)
	mind = mind.Pressing(action)
	assert.Equal(t, 1, mind.Repeats)

	mind.Menu = menuOn(ground, 9, radio, panelExpected("pushback"))
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	mind = mind.Pressing(action)
	assert.Zero(t, mind.Repeats)
}

// A readback is never repeated this way: it has its own rule (#1080).
func TestAReadbackIsNotMadeAgainBySilence(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 3, readback)}
	action, _ := aipilot.Decide(mind)
	mind = mind.Pressing(action)
	mind.PressedAt = pressedAt
	_, again := aipilot.Repeat(mind, pressedAt.Add(time.Hour))
	assert.False(t, again)
}

func panelExpected(key string) panel.PilotMenuItem {
	return panel.PilotMenuItem{Key: key, Label: key, Sentence: key, Expected: true}
}
