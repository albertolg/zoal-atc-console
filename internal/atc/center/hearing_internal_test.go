package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

func TestParseJudgementRanksActsByCentersPriority(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"check_in","confidence":0.92,"slots":{"altitude_ft":"5000"}}]}`)
	require.NoError(t, err)
	scenario.AssertAct(t, heard.primary(), "check_in", map[string]string{"altitude_ft": "5000"})
	assert.Equal(t, []string{"radio_check"}, heard.Also())
	assert.False(t, heard.Doubted)
}

func TestParseJudgementPutsAMaydayFirstWhereverItWasListed(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"readback","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"distress","confidence":0.95,"slots":{"problem":"engine fire"}}]}`)
	require.NoError(t, err)
	scenario.AssertAct(t, heard.primary(), intentDistress, map[string]string{"problem": "engine fire"})
	assert.Equal(t, []string{"readback"}, heard.Also())
}

func TestParseJudgementDropsAnUnsureActBehindTheFirst(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"check_in","confidence":0.9,"slots":{},` +
		`"also":[{"intent":"radio_check","confidence":0.3}]}`)
	require.NoError(t, err)
	assert.Equal(t, intent("check_in"), heard.primary().Intent)
	assert.Empty(t, heard.Also())
}

func TestParseJudgementDoubtsAnUnsureActWithNothingConfidentBehindIt(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"check_in","confidence":0.3,"slots":{"altitude_ft":"5000"}}`)
	require.NoError(t, err)
	assert.Equal(t, intentUnknown, heard.primary().Intent)
	assert.Empty(t, heard.primary().Slots, "a half-heard value goes with the reading")
	assert.True(t, heard.Doubted)
}

// An unsure first act with a confident mayday behind it is the mayday, never a
// transmission in doubt.
func TestParseJudgementDoesNotDoubtAConfidentMaydayBehindAnUnsureAct(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"check_in","confidence":0.3,"slots":{},` +
		`"also":[{"intent":"distress","confidence":0.95}]}`)
	require.NoError(t, err)
	assert.Equal(t, intentDistress, heard.primary().Intent)
	assert.False(t, heard.Doubted)
}

func TestParseJudgementRefusesMoreThanThreeActs(t *testing.T) {
	_, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},"also":[` +
		`{"intent":"readback","confidence":0.9},{"intent":"check_in","confidence":0.9},` +
		`{"intent":"unknown","confidence":0.9}]}`)
	assert.Error(t, err)
}

func TestParseJudgementRefusesAnActNotOnCentersList(t *testing.T) {
	_, err := parseJudgement(`{"intent":"radio_check","confidence":0.9,"slots":{},"also":[{"intent":"taxi_request","confidence":0.9}]}`)
	assert.Error(t, err)
}

// A malformed tail behind a good first act keeps the first act, unless the
// malformed part might have been an emergency.
func TestParseJudgementSalvagesABrokenTailOnlyWhenItIsNoEmergency(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"check_in","confidence":0.92,"slots":{},"also":[{"intent":"radio_check","slots:{}}]}`)
	require.NoError(t, err)
	assert.Equal(t, intent("check_in"), heard.primary().Intent)

	_, err = parseJudgement(`{"intent":"readback","confidence":0.92,"slots":{},"also":[{"intent":"distress","slots:{}}]}`)
	assert.Error(t, err, "a mayday that might have been lost is a say again, not a readback")
}

// A request made in the same call as an emergency belongs to the emergency,
// whichever act the model filed it under. A value that was only read back does
// not.
func TestParseJudgementGivesAnEmergencyWhatTheRestOfTheCallAskedFor(t *testing.T) {
	heard, err := parseJudgement(`{"intent":"distress","confidence":0.98,"slots":{"problem":"engine fire"},` +
		`"also":[{"intent":"landing_request","confidence":0.93,"slots":{"airport":"KPUB"}}]}`)
	require.NoError(t, err)
	primary := heard.primary()
	assert.Equal(t, "KPUB", primary.Slot("airport"))

	heard, err = parseJudgement(`{"intent":"distress","confidence":0.98,` +
		`"also":[{"intent":"readback","confidence":0.93,"slots":{"airport":"KPUB"}}]}`)
	require.NoError(t, err)
	withoutIt := heard.primary()
	assert.Empty(t, withoutIt.Slot("airport"))
}
