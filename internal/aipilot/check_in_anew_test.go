package aipilot_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
)

// from is a position offering the check-in on a channel.
func from(station string, role contract.Role, hz contract.FrequencyHz, revision uint64) *panel.PilotMenu {
	return &panel.PilotMenu{FrequencyHz: hz, Role: role, Station: station, Revision: revision, Items: []panel.PilotMenuItem{checkIn}}
}

// checksIn presses the check-in and has the position answer it, still offering it.
func checksIn(t *testing.T, mind aipilot.Mind) aipilot.Mind {
	t.Helper()
	action, ok := aipilot.Decide(mind)
	require.True(t, ok, "checks in with %s", mind.Menu.Station)
	require.Equal(t, checkIn.Key, action.Item.Key)
	menu := *mind.Menu
	mind = mind.Pressing(action)
	mind.Heard++
	menu.Revision++
	mind.Menu = &menu
	return mind
}

// echoedOutBy is a pilot who has called a position until it will not again.
func echoedOutBy(t *testing.T, menu *panel.PilotMenu) aipilot.Mind {
	t.Helper()
	mind := aipilot.Mind{Tuned: menu.FrequencyHz, Menu: menu}
	for range 1 + aipilot.MaxEchoes {
		mind = checksIn(t, mind)
	}
	_, ok := aipilot.Decide(mind)
	require.False(t, ok, "not for ever")
	return mind
}

// RPA4768 over O'Hare on 26 December: three Centers each answered its check-in
// with "radar contact" and nothing to read back. Tuned to Approach on 124.7 it
// never called, taking the three answers for echoes of a call to Approach, and
// flew over the field and on.
func TestAPilotChecksInWithEveryPositionItIsHandedTo(t *testing.T) {
	ctx := t.Context()
	bound(t, &aipilot.ReactionMin, &aipilot.ReactionMax, 0, time.Millisecond)
	bound(t, &aipilot.TuneMin, &aipilot.TuneMax, 0, time.Millisecond)
	pilots, streams := quietPilot(t, nil)
	go func() { _ = pilots.Run(ctx) }()

	positions := []*panel.PilotMenu{
		from("KZID_CTR", contract.RoleCenter, 121900000, 1),
		from("KZAU_CTR_135900", contract.RoleCenter, 135900000, 1),
		from("KZAU_CTR_127550", contract.RoleCenter, 127550000, 1),
		from("KORD_APP_4", contract.RoleApproach, 124700000, 0),
	}
	for i, menu := range positions {
		pilots.Menu(aircraft.FlightID, *menu)
		require.Eventually(t, func() bool { return slices.Contains(pressed(t, ctx, streams), checkIn.Key) },
			5*time.Second, 20*time.Millisecond, "checks in with %s", menu.Station)
		if i == len(positions)-1 {
			break
		}
		answered := *menu
		answered.Revision, answered.Items = menu.Revision+1, []panel.PilotMenuItem{radio}
		pilots.Menu(aircraft.FlightID, answered)
		pilots.Heard(aipilot.Heard{FlightID: aircraft.FlightID, Generation: uint64(i + 1), At: time.Now(),
			Elements: []contract.Element{{Kind: contract.ElementContact, Frequency: positions[i+1].FrequencyHz}}})
	}
}

// A pilot sent back to a position it called before checks in as if for the first
// time, even where it had stopped calling, and even if it called nobody between.
func TestAPilotSentBackToAPositionChecksInAgain(t *testing.T) {
	mind := echoedOutBy(t, from("KORD_APP", contract.RoleApproach, 119000000, 1))
	menu := mind.Menu
	mind = mind.Tuning(124700000)
	mind.Menu = nil
	mind = mind.Tuning(119000000)
	mind.Menu = menu
	assert.Zero(t, mind.Repeats)
	checksIn(t, mind)
}

// Another position on the channel the pilot is on, as when a terminal and the
// centre above it share one, is owed a check-in of its own.
func TestAnotherPositionOnTheChannelIsCalledToo(t *testing.T) {
	mind := echoedOutBy(t, from("CYYZ_APP", contract.RoleApproach, 119000000, 1))
	mind.Menu = from("CZYZ_CTR", contract.RoleCenter, 119000000, 1)
	mind = checksIn(t, mind)

	mind.Menu = from("CYYZ_APP", contract.RoleApproach, 119000000, 9)
	_, ok := aipilot.Decide(mind)
	assert.False(t, ok, "the first is still not called again")
}

// Two positions on one channel that both go on asking are not called in turn
// for ever.
func TestTwoPositionsAskingInTurnAreNotCalledForever(t *testing.T) {
	mind := aipilot.Mind{Tuned: 119000000}
	presses := 0
	for revision := uint64(1); revision < 40; revision++ {
		mind.Menu = from("CYYZ_APP", contract.RoleApproach, 119000000, revision)
		if revision%2 == 0 {
			mind.Menu = from("CZYZ_CTR", contract.RoleCenter, 119000000, revision)
		}
		if _, ok := aipilot.Decide(mind); ok {
			mind = checksIn(t, mind)
			presses++
		}
	}
	assert.Equal(t, 2*(1+aipilot.MaxEchoes), presses)
}

// The console that flies the aircraft on has the count, and one that takes it
// over from a console that kept none starts it again.
func TestTheCountGoesWithThePilotToAnotherConsole(t *testing.T) {
	mind := echoedOutBy(t, from("KORD_APP", contract.RoleApproach, 119000000, 1))
	saved, err := json.Marshal(mind)
	require.NoError(t, err)
	var resumed aipilot.Mind
	require.NoError(t, json.Unmarshal(saved, &resumed))
	_, ok := aipilot.Decide(resumed)
	assert.False(t, ok, "still not called again")
	next := resumed.Tuning(124700000)
	next.Menu = from("KORD_APP_4", contract.RoleApproach, 124700000, 0)
	checksIn(t, next)

	var older aipilot.Mind
	require.NoError(t, json.Unmarshal([]byte(`{"PressedKey":"check_in","PressedHeard":2,"Heard":3,"Echoes":2}`), &older))
	older.Tuned, older.Menu = 124700000, from("KORD_APP_4", contract.RoleApproach, 124700000, 0)
	checksIn(t, older)
}

// Calls nobody answered on one channel do not use up the calls on the next.
func TestTheRepeatsStartAgainOnAnotherChannel(t *testing.T) {
	mind := calledOnce(t)
	mind.Repeats = aipilot.MaxRepeats
	mind = mind.Tuning(tower)
	mind.Menu = menuOn(tower, 1, taxi)
	action, ok := aipilot.Decide(mind)
	require.True(t, ok)
	mind = mind.Pressing(action)
	mind.PressedAt = pressedAt
	_, again := aipilot.Repeat(mind, pressedAt.Add(aipilot.RepeatMax))
	assert.True(t, again)
}
