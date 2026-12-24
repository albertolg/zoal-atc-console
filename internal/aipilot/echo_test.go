package aipilot_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

var checkIn = panel.PilotMenuItem{Key: "check_in", Label: "Check in", Sentence: "Approach, Delta twenty-nine twelve", Expected: true}

// answered is the position replying, with a new menu that offers the same
// call: what Palm Beach's position with no airport said to every check-in
// (#1302).
func answered(mind aipilot.Mind, revision uint64) aipilot.Mind {
	mind.Heard++
	mind.Menu = menuOn(ground, revision, checkIn)
	return mind
}

// A call the position answers and asks for again is made again, twice, and
// then not: DAL2912 checked in 216 times in a minute. The stall is the
// position's, and is reported as such.
func TestACallAnsweredWithTheSameCallIsNotMadeForever(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, checkIn)}
	presses := 0
	for revision := uint64(2); revision < 20; revision++ {
		action, ok := aipilot.Decide(mind)
		if !ok {
			break
		}
		require.Equal(t, "check_in", action.Item.Key)
		mind = mind.Pressing(action)
		presses++
		mind = answered(mind, revision)
	}
	assert.Equal(t, 1+aipilot.MaxEchoes, presses, "the call, and MaxEchoes more")

	item, echoing := aipilot.Echoing(mind)
	require.True(t, echoing)
	assert.Equal(t, "check_in", item.Key)
	stall, stalled := aipilot.Stalled(mind)
	require.True(t, stalled)
	assert.Equal(t, aipilot.StallSameAnswer, stall)
}

// A different call resets the count: a position report after "say position"
// is the conversation moving on, and a check-in on the next position is a
// call of its own.
func TestADifferentCallStartsTheCountAgain(t *testing.T) {
	report := panel.PilotMenuItem{Key: "position_report", Sentence: "Palm Beach, Delta 2912, 3800 feet", Expected: true}
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, checkIn)}
	for revision := uint64(2); revision < 2+aipilot.MaxEchoes; revision++ {
		action, ok := aipilot.Decide(mind)
		require.True(t, ok)
		mind = answered(mind.Pressing(action), revision)
	}
	mind.Menu = menuOn(ground, 10, report)
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	mind = mind.Pressing(action)
	assert.Zero(t, mind.Echoes)

	mind = answered(mind, 11)
	action, ok = aipilot.Decide(mind)
	require.True(t, ok, "the check-in is a new call after a different one")
	assert.Equal(t, "check_in", action.Item.Key)
}

// An unanswered call is the Repeat rule's, not this one's: nothing heard since
// is no answer at all.
func TestAnUnansweredCallIsNoEcho(t *testing.T) {
	mind := aipilot.Mind{Tuned: ground, Menu: menuOn(ground, 1, checkIn)}
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	mind = mind.Pressing(action)
	mind.Pressed = false // as Repeat leaves it
	mind = mind.Pressing(action)
	assert.Zero(t, mind.Echoes)
}
